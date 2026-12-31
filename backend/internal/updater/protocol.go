package updater

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"time"
)

const (
	// StageChecking indicates manifest verification is running.
	StageChecking = "checking"
	// StageBackingUp indicates a pre-update data snapshot is being created.
	StageBackingUp = "backing_up"
	// StageDownloading indicates the release tarball is downloading and verifying.
	StageDownloading = "downloading"
	// StageInstalling indicates the release binary is being staged and smoke-tested.
	StageInstalling = "installing"
	// StageRestarting indicates homestead-manager.service is restarting onto the new symlink.
	StageRestarting = "restarting"
	// StageVerifying indicates the post-restart health gate is polling /api/health.
	StageVerifying = "verifying"
	// StageRollingBack indicates an automatic or manual rollback is in progress.
	StageRollingBack = "rolling_back"
	// StageSucceeded indicates the update or rollback completed healthy.
	StageSucceeded = "succeeded"
	// StageRolledBack indicates an update failed and reverted to the previous release.
	StageRolledBack = "rolled_back"
	// StageFailed indicates an operation aborted before activation or rollback also failed.
	StageFailed = "failed"
)

// ErrUpdaterUnavailable indicates the privileged updater socket is not reachable.
var ErrUpdaterUnavailable = errors.New("updater service unavailable")

// Request is a newline-delimited JSON command sent over the updater Unix socket.
type Request struct {
	Action  string `json:"action"`
	Version string `json:"version,omitempty"`
	Channel string `json:"channel,omitempty"`
}

// Response is a newline-delimited JSON message streamed back by homestead-updater.
type Response struct {
	Type     string          `json:"type"`
	Event    *ProgressEvent  `json:"event,omitempty"`
	Status   *StatusSnapshot `json:"status,omitempty"`
	Error    string          `json:"error,omitempty"`
	Accepted bool            `json:"accepted,omitempty"`
}

// ProgressEvent reports a single update or rollback lifecycle stage.
type ProgressEvent struct {
	Stage     string    `json:"stage"`
	Message   string    `json:"message"`
	Version   string    `json:"version,omitempty"`
	Timestamp time.Time `json:"timestamp"`
}

// AvailableUpdate describes a verified newer release offered to the user.
type AvailableUpdate struct {
	Version      string    `json:"version"`
	ReleaseNotes string    `json:"release_notes"`
	ReleasedAt   time.Time `json:"released_at"`
	DownloadSize int64     `json:"download_size"`
	Channel      string    `json:"channel"`
}

// LastResult records the outcome of the most recent update or rollback attempt.
type LastResult struct {
	State         string    `json:"state"`
	TargetVersion string    `json:"target_version"`
	ActiveVersion string    `json:"active_version"`
	Reason        string    `json:"reason,omitempty"`
	FinishedAt    time.Time `json:"finished_at"`
}

// StatusSnapshot summarizes updater state for both CLI and HTTP API callers.
type StatusSnapshot struct {
	CurrentVersion   string           `json:"current_version"`
	PreviousVersion  string           `json:"previous_version"`
	UpdaterAvailable bool             `json:"updater_available"`
	AvailableUpdate  *AvailableUpdate `json:"available_update,omitempty"`
	LastResult       *LastResult      `json:"last_result,omitempty"`
	LastCheckedAt    *time.Time       `json:"last_checked_at,omitempty"`
	CheckError       string           `json:"check_error,omitempty"`
}

// SocketClient talks to the socket-activated homestead-updater over a Unix socket.
type SocketClient struct {
	socketPath string
	dialer     net.Dialer
}

// NewSocketClient returns a client targeting the configured Unix socket path.
func NewSocketClient(socketPath string) *SocketClient {
	return &SocketClient{
		socketPath: socketPath,
		dialer:     net.Dialer{Timeout: 5 * time.Second},
	}
}

const maxUpdaterLineBytes = 1024 * 1024

// Status queries the privileged updater for current/previous releases and last outcome.
func (client *SocketClient) Status(ctx context.Context) (StatusSnapshot, error) {
	conn, err := client.dial(ctx)
	if err != nil {
		return StatusSnapshot{}, err
	}
	stopCancel := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stopCancel()
	defer conn.Close()
	if deadline, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(deadline)
	}
	if err := writeJSONLine(conn, Request{Action: "status"}); err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return StatusSnapshot{}, ctxErr
		}
		return StatusSnapshot{}, err
	}
	scanner := bufio.NewScanner(conn)
	scanner.Buffer(make([]byte, 0, 64*1024), maxUpdaterLineBytes)
	resp, err := readResponseLine(scanner)
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return StatusSnapshot{}, ctxErr
		}
		return StatusSnapshot{}, err
	}
	if resp.Error != "" {
		return StatusSnapshot{}, errors.New(resp.Error)
	}
	if resp.Status == nil {
		return StatusSnapshot{}, errors.New("updater returned empty status")
	}
	return *resp.Status, nil
}

// StreamAction sends an apply or rollback command and forwards every progress event.
func (client *SocketClient) StreamAction(ctx context.Context, req Request, onEvent func(ProgressEvent)) (StatusSnapshot, error) {
	conn, err := client.dial(ctx)
	if err != nil {
		return StatusSnapshot{}, err
	}
	stopCancel := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stopCancel()
	defer conn.Close()
	if deadline, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(deadline)
	}
	if err := writeJSONLine(conn, req); err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return StatusSnapshot{}, ctxErr
		}
		return StatusSnapshot{}, err
	}
	scanner := bufio.NewScanner(conn)
	scanner.Buffer(make([]byte, 0, 64*1024), maxUpdaterLineBytes)
	var finalStatus StatusSnapshot
	sawStatus := false
	for scanner.Scan() {
		var resp Response
		if err := json.Unmarshal(scanner.Bytes(), &resp); err != nil {
			return finalStatus, fmt.Errorf("decode updater response: %w", err)
		}
		if resp.Event != nil && onEvent != nil {
			onEvent(*resp.Event)
		}
		if resp.Status != nil {
			finalStatus = *resp.Status
			sawStatus = true
		}
		if resp.Error != "" {
			return finalStatus, errors.New(resp.Error)
		}
	}
	if err := scanner.Err(); err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return finalStatus, ctxErr
		}
		return finalStatus, fmt.Errorf("read updater stream: %w", err)
	}
	if ctxErr := ctx.Err(); ctxErr != nil {
		return finalStatus, ctxErr
	}
	if !sawStatus {
		return finalStatus, errors.New("updater stream closed before sending a final status")
	}
	return finalStatus, nil
}

// dial connects to the Unix domain socket, wrapping missing sockets as ErrUpdaterUnavailable.
func (client *SocketClient) dial(ctx context.Context) (net.Conn, error) {
	conn, err := client.dialer.DialContext(ctx, "unix", client.socketPath)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrUpdaterUnavailable, err)
	}
	return conn, nil
}

// writeJSONLine encodes one request object followed by a newline.
func writeJSONLine(conn net.Conn, value interface{}) error {
	payload, err := json.Marshal(value)
	if err != nil {
		return err
	}
	payload = append(payload, '\n')
	_, err = conn.Write(payload)
	return err
}

// readResponseLine reads and parses a single JSON line from the updater socket.
func readResponseLine(scanner *bufio.Scanner) (Response, error) {
	if !scanner.Scan() {
		if err := scanner.Err(); err != nil {
			return Response{}, err
		}
		return Response{}, errors.New("updater closed connection without response")
	}
	var resp Response
	if err := json.Unmarshal(scanner.Bytes(), &resp); err != nil {
		return Response{}, fmt.Errorf("decode updater response: %w", err)
	}
	return resp, nil
}
