import { createContext, createSignal, useContext, type Accessor, type JSX } from 'solid-js';

import { isThemeMode, type ThemeMode } from '@/types/settingsTypes';

export type { ThemeMode };

const THEME_STORAGE_KEY = 'homestead.theme';

/** Reads the cached browser theme safely for flash-free initial paint. */
function readCachedTheme(): ThemeMode | undefined {
  try {
    const raw = window.localStorage.getItem(THEME_STORAGE_KEY);
    return isThemeMode(raw) ? raw : undefined;
  } catch {
    return undefined;
  }
}

/** Persists the active theme locally so reloads avoid flashing the wrong palette. */
function writeCachedTheme(mode: ThemeMode): void {
  try {
    window.localStorage.setItem(THEME_STORAGE_KEY, mode);
  } catch {
    // Ignore storage errors in restricted browsing modes.
  }
}

/** Values exposed by the theme context to consuming components. */
interface ThemeContextValue {
  readonly mode: Accessor<ThemeMode>;
  readonly setMode: (mode: ThemeMode) => void;
  readonly applyServerDefault: (mode: ThemeMode) => void;
}

const ThemeContext = createContext<ThemeContextValue>();

/**
 * Provides theme state, caches selections in localStorage, and applies data-theme to the root.
 * @param props - Provider children.
 * @returns The provider element containing its children.
 */
export function ThemeProvider(props: { children: JSX.Element }): JSX.Element {
  const initialTheme: ThemeMode = readCachedTheme() ?? 'dark';
  const [mode, setModeSignal] = createSignal<ThemeMode>(initialTheme);

  /** Updates the theme signal, localStorage cache, and document theme selector. */
  const setMode = (nextMode: ThemeMode): void => {
    setModeSignal(nextMode);
    writeCachedTheme(nextMode);
    document.documentElement.dataset.theme = nextMode;
  };

  /** Applies the server default only when this browser has no saved local override. */
  const applyServerDefault = (serverMode: ThemeMode): void => {
    if (readCachedTheme() !== undefined) return;
    setModeSignal(serverMode);
    document.documentElement.dataset.theme = serverMode;
  };

  document.documentElement.dataset.theme = initialTheme;
  return (
    <ThemeContext.Provider value={{ mode, setMode, applyServerDefault }}>
      {props.children}
    </ThemeContext.Provider>
  );
}

/**
 * Reads theme state from the nearest ThemeProvider.
 * @returns The current theme accessor, setter, and server-default initializer.
 * @throws If called outside a ThemeProvider.
 */
export function useTheme(): ThemeContextValue {
  const context = useContext(ThemeContext);
  if (!context) throw new Error('useTheme must be used within ThemeProvider');
  return context;
}
