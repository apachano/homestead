package updater

import (
	"archive/tar"
	"compress/gzip"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

const (
	// DefaultBackupRetention is the number of pre-update backups retained on disk.
	DefaultBackupRetention = 5
	// maxRestoreFileBytes prevents runaway writes when extracting state.json from a backup.
	maxRestoreFileBytes = 16 << 20 // 16 MiB
)

// BackupOptions configures pre-update backup snapshot creation.
type BackupOptions struct {
	DataDir         string
	MarketplaceFile string
	FromVersion     string
	ToVersion       string
	Now             time.Time
}

// CreateBackup writes an atomic tar.gz snapshot of state.json, compose files, and marketplace.json.
func CreateBackup(opts BackupOptions) (string, error) {
	backupDir := filepath.Join(opts.DataDir, "backups")
	if err := os.MkdirAll(backupDir, 0o700); err != nil {
		return "", fmt.Errorf("create backup directory: %w", err)
	}
	now := opts.Now
	if now.IsZero() {
		now = time.Now().UTC()
	}
	name := fmt.Sprintf("pre-update-%s-to-%s-%d.tar.gz",
		sanitizeLabel(opts.FromVersion), sanitizeLabel(opts.ToVersion), now.UnixNano())
	finalPath := filepath.Join(backupDir, name)
	tempFile, err := os.CreateTemp(backupDir, ".backup-*.tmp")
	if err != nil {
		return "", fmt.Errorf("create temp backup: %w", err)
	}
	tempPath := tempFile.Name()
	defer os.Remove(tempPath)
	if err := writeBackupArchive(tempFile, opts); err != nil {
		_ = tempFile.Close()
		return "", err
	}
	if err := tempFile.Chmod(0o600); err != nil {
		_ = tempFile.Close()
		return "", err
	}
	if err := tempFile.Sync(); err != nil {
		_ = tempFile.Close()
		return "", err
	}
	if err := tempFile.Close(); err != nil {
		return "", err
	}
	if err := os.Rename(tempPath, finalPath); err != nil {
		return "", fmt.Errorf("commit backup archive: %w", err)
	}
	if err := syncDir(backupDir); err != nil {
		return "", err
	}
	return finalPath, nil
}

// writeBackupArchive streams state.json, app compose files, and marketplace.json into a gzip tar.
func writeBackupArchive(dst io.Writer, opts BackupOptions) error {
	gzWriter := gzip.NewWriter(dst)
	tarWriter := tar.NewWriter(gzWriter)
	statePath := filepath.Join(opts.DataDir, "state.json")
	if err := addFileIfExists(tarWriter, statePath, "state.json"); err != nil {
		return err
	}
	if opts.MarketplaceFile != "" {
		if err := addFileIfExists(tarWriter, opts.MarketplaceFile, "marketplace.json"); err != nil {
			return err
		}
	}
	appsDir := filepath.Join(opts.DataDir, "apps")
	if err := addComposeFiles(tarWriter, appsDir); err != nil {
		return err
	}
	if err := tarWriter.Close(); err != nil {
		return err
	}
	return gzWriter.Close()
}

// addComposeFiles adds each apps/<app>/docker-compose.yml file if present.
func addComposeFiles(tarWriter *tar.Writer, appsDir string) error {
	entries, err := os.ReadDir(appsDir)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("read apps directory: %w", err)
	}
	for _, entry := range entries {
		if !entry.IsDir() || entry.Type()&os.ModeSymlink != 0 {
			continue
		}
		composePath := filepath.Join(appsDir, entry.Name(), "docker-compose.yml")
		archiveName := filepath.Join("apps", entry.Name(), "docker-compose.yml")
		if err := addFileIfExists(tarWriter, composePath, filepath.ToSlash(archiveName)); err != nil {
			return err
		}
	}
	return nil
}

// addFileIfExists copies a regular non-symlink file into the tar archive when it exists.
func addFileIfExists(tarWriter *tar.Writer, sourcePath string, archiveName string) error {
	info, err := os.Lstat(sourcePath)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("stat %s: %w", sourcePath, err)
	}
	if !info.Mode().IsRegular() {
		return nil
	}
	file, err := os.Open(sourcePath)
	if err != nil {
		return fmt.Errorf("open %s: %w", sourcePath, err)
	}
	defer file.Close()
	header := &tar.Header{
		Name:    archiveName,
		Size:    info.Size(),
		Mode:    int64(info.Mode().Perm()),
		ModTime: info.ModTime(),
	}
	if err := tarWriter.WriteHeader(header); err != nil {
		return err
	}
	_, err = io.Copy(tarWriter, file)
	return err
}

// RestoreStateFromBackup atomically restores state.json from a pre-update archive.
func RestoreStateFromBackup(archivePath string, statePath string, uid int, gid int) error {
	file, err := os.Open(archivePath)
	if err != nil {
		return fmt.Errorf("open backup %s: %w", archivePath, err)
	}
	defer file.Close()
	gzReader, err := gzip.NewReader(file)
	if err != nil {
		return fmt.Errorf("open backup gzip: %w", err)
	}
	defer gzReader.Close()
	tarReader := tar.NewReader(gzReader)
	for {
		header, err := tarReader.Next()
		if errors.Is(err, io.EOF) {
			return errors.New("backup archive does not contain state.json")
		}
		if err != nil {
			return fmt.Errorf("read backup archive: %w", err)
		}
		if filepath.Clean(header.Name) != "state.json" || header.Typeflag != tar.TypeReg {
			continue
		}
		data, err := io.ReadAll(io.LimitReader(tarReader, maxRestoreFileBytes+1))
		if err != nil {
			return fmt.Errorf("read state.json from backup: %w", err)
		}
		if int64(len(data)) > maxRestoreFileBytes {
			return errors.New("state.json in backup exceeds size limit")
		}
		return writeFileAtomic(statePath, data, 0o600, uid, gid)
	}
}

// PruneBackups deletes older pre-update archives, keeping at most keep newest files.
func PruneBackups(backupDir string, keep int) error {
	if keep < 1 {
		keep = DefaultBackupRetention
	}
	entries, err := os.ReadDir(backupDir)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	type backupFile struct {
		path    string
		modTime time.Time
	}
	var backups []backupFile
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasPrefix(entry.Name(), "pre-update-") || !strings.HasSuffix(entry.Name(), ".tar.gz") {
			continue
		}
		info, err := entry.Info()
		if err != nil {
			continue
		}
		backups = append(backups, backupFile{
			path:    filepath.Join(backupDir, entry.Name()),
			modTime: info.ModTime(),
		})
	}
	sort.Slice(backups, func(i int, j int) bool {
		return backups[i].modTime.After(backups[j].modTime)
	})
	for idx := keep; idx < len(backups); idx++ {
		if err := os.Remove(backups[idx].path); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	return nil
}

// writeFileAtomic writes bytes via temp file, fsync, optional chown, and rename.
func writeFileAtomic(targetPath string, data []byte, perm fs.FileMode, uid int, gid int) error {
	dir := filepath.Dir(targetPath)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	temp, err := os.CreateTemp(dir, ".restore-*.tmp")
	if err != nil {
		return err
	}
	tempPath := temp.Name()
	defer os.Remove(tempPath)
	if err := temp.Chmod(perm); err != nil {
		_ = temp.Close()
		return err
	}
	if _, err := temp.Write(data); err != nil {
		_ = temp.Close()
		return err
	}
	if err := temp.Sync(); err != nil {
		_ = temp.Close()
		return err
	}
	if err := temp.Close(); err != nil {
		return err
	}
	if uid >= 0 && gid >= 0 {
		if err := os.Chown(tempPath, uid, gid); err != nil {
			return err
		}
	}
	if err := os.Rename(tempPath, targetPath); err != nil {
		return err
	}
	return syncDir(dir)
}

// sanitizeLabel keeps archive filenames free of path separators and spaces.
func sanitizeLabel(raw string) string {
	cleaned := strings.TrimSpace(raw)
	if cleaned == "" {
		return "unknown"
	}
	replacer := strings.NewReplacer("/", "-", "\\", "-", " ", "-", "..", "-")
	return replacer.Replace(cleaned)
}

// syncDir fsyncs a directory so renames and symlink swaps survive sudden power loss.
func syncDir(path string) error {
	dir, err := os.Open(path)
	if err != nil {
		return err
	}
	defer dir.Close()
	return dir.Sync()
}
