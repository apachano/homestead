import { createContext, createSignal, useContext, type Accessor, type JSX } from 'solid-js';

/** Supported application color themes. */
export type ThemeMode = 'dark' | 'light';

/** Values exposed by the theme context to consuming components. */
interface ThemeContextValue {
  readonly mode: Accessor<ThemeMode>;
  readonly setMode: (mode: ThemeMode) => void;
}

const ThemeContext = createContext<ThemeContextValue>();

/**
 * Provides theme state and applies the selected theme to the document root.
 * @param props - Provider children.
 * @returns The provider element containing its children.
 */
export function ThemeProvider(props: { children: JSX.Element }): JSX.Element {
  const [mode, setModeSignal] = createSignal<ThemeMode>('dark');
  /** Updates the theme signal and the document's theme selector. */
  const setMode = (nextMode: ThemeMode): void => {
    setModeSignal(nextMode);
    document.documentElement.dataset.theme = nextMode;
  };
  document.documentElement.dataset.theme = 'dark';
  return (
    <ThemeContext.Provider value={{ mode, setMode }}>
      {props.children}
    </ThemeContext.Provider>
  );
}

/**
 * Reads theme state from the nearest ThemeProvider.
 * @returns The current theme accessor and its setter.
 * @throws If called outside a ThemeProvider.
 */
export function useTheme(): ThemeContextValue {
  const context = useContext(ThemeContext);
  if (!context) throw new Error('useTheme must be used within ThemeProvider');
  return context;
}
