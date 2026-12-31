# Homestead Manager Style Guide

> Full-stack SolidJS (TypeScript) + Go — Strict Edition (rev. 2)

---

## Table of Contents

1. [General Principles](#1-general-principles)
2. [TypeScript (Frontend)](#2-typescript-frontend)
   - [Types & Interfaces](#types--interfaces)
   - [Naming Conventions](#naming-conventions)
   - [Functions](#functions)
3. [SolidJS (Frontend)](#3-solidjs-frontend)
   - [Component Rules](#component-rules)
   - [Modals](#modals)
   - [Reactivity & State](#reactivity--state)
   - [Styles & Theming](#styles--theming)
4. [Go (Backend)](#4-go-backend)
   - [Package & Naming Conventions](#package--naming-conventions)
   - [HTTP Handlers & Services](#http-handlers--services)
   - [Concurrency & SSE Telemetry](#concurrency--sse-telemetry)
   - [Error Handling & Security](#error-handling--security)
   - [Compose Deployment Policy](#compose-deployment-policy)
   - [Configuration & Logging](#configuration--logging)
5. [File & Folder Structure](#5-file--folder-structure)
   - [Components vs Modules vs Modals](#components-vs-modules-vs-modals)
   - [File Naming Conventions](#file-naming-conventions)
   - [Type & Contract Conventions](#type--contract-conventions)
   - [General Rules](#general-rules)
6. [Imports](#6-imports)
7. [Comments & Documentation](#7-comments--documentation)
8. [Testing](#8-testing)
9. [Tooling & CI](#9-tooling--ci)
10. [Git & Commits](#10-git--commits)

---

## 1. General Principles

- **Clarity over cleverness.** Code should be readable without surrounding context.
- **Explicit over implicit.** Avoid relying on inference where an explicit type, contract, or name clarifies intent.
- **Consistency over preference.** Follow this guide's conventions by default. Raise disagreements explicitly rather than silently deviating or suppressing rules.
- **Single responsibility.** Every file, struct, component, and function must have one clear responsibility.
- **Rules are enforced by tooling where possible.** If a rule in this guide can be a lint rule, it should be one (see [Tooling & CI](#9-tooling--ci)). A rule that only exists in prose will drift.

---

## 2. TypeScript (Frontend)

### Types & Interfaces

- Always use explicit return types on functions.
- Prefer `interface` for object shapes and API payloads; use `type` for unions, intersections, and aliases.
- Never use `any`. Use `unknown` when a type is genuinely unknown, then narrow it with explicit type guards (`data is MyType`). Never narrow with `as` casts inside a guard.
- Never use non-null assertions (`!`) unless accompanied by a comment explaining why the value is guaranteed to exist.
- **`readonly` on wire types:** every property of an interface that mirrors a backend payload (telemetry, configuration, request bodies) is `readonly`. Updates replace the object or go through the store setter; they never mutate the payload. Mutable UI-only state uses a separate, non-wire type.
- Prefer string literal unions over `enum`. When a union must also exist at runtime (for guards or dropdowns), derive it from a `const` array.

```ts
// ✅ Good — union derived from a runtime array, fully readonly wire type
export const CONTAINER_STATUSES = ['running', 'exited', 'restarting', 'paused'] as const;
export type ContainerStatus = (typeof CONTAINER_STATUSES)[number];

export interface ContainerTelemetry {
  readonly id: string;
  readonly name: string;
  readonly status: ContainerStatus;
  readonly cpu_percent: number;
  readonly memory_bytes: number;
}

export function formatMemory(bytes: number): string { ... }

// ❌ Bad
export function formatMemory(bytes: any): any { ... }
```

### Naming Conventions

| Construct                 | Convention          | Example                       |
| ------------------------- | ------------------- | ----------------------------- |
| Variables & functions     | `camelCase`         | `deployComposeStack`          |
| Interfaces & types        | `PascalCase`        | `ContainerTelemetry`          |
| Constants (module-level)  | `UPPER_SNAKE_CASE`  | `SSE_RECONNECT_DELAY_MS`      |
| SolidJS components        | `PascalCase`        | `ContainerCard`               |
| Files (components)        | `PascalCase.tsx`    | `ContainerCard.tsx`           |
| Files (utils/services)    | `camelCase.ts`      | `containerService.ts`         |
| Boolean variables/signals | `is/has/can` prefix | `isDeploying`, `hasCollision` |
| Wire-type properties      | `snake_case`        | `cpu_percent`, `app_name`     |

- Names must describe **what the entity is or does**, not how it is implemented.
- Avoid abbreviations unless universally understood (`id`, `url`, `api`, `mdns`, `sse`).
- Never use single-letter variable names outside of short loop indices or generic type constraints.
- **Wire-type exception:** properties on interfaces in `src/types/*Types.ts` that mirror a Go `json:"snake_case"` tag keep the `snake_case` spelling exactly. There is no camelCase/snake_case mapping layer; what Go sends is what the frontend reads. The ESLint `camelcase` rule is disabled for those files only.

### Functions

- Functions should do one thing. If you need "and" to describe it, split it.
- Maximum function length: **80 lines**, measured from signature to closing brace. For SolidJS components, JSX counts toward the limit; extract sub-components when you reach it. The same limit applies to Go functions.
- Maximum parameter count: **3**. Beyond that, accept an options interface.
- Prefer named functions over anonymous ones for anything reused or debugged.
- All exported functions must have a JSDoc comment documenting their purpose, `@param`, and `@returns`.
- Use `async/await` over raw `.then()` Promise chains. Never silently swallow errors in `catch` blocks.

---

## 3. SolidJS (Frontend)

### Component Rules

- All components must be named function declarations — never `const Component = () => ...` or anonymous default exports.
- One component per file. The filename must match the component name (`ContainerCard.tsx`).
- Props must always have an explicit `interface` defined directly above the component (`ContainerCardProps`).
- **Never destructure `props`** in the component signature or body. Always access properties via `props.<property>` or use `splitProps` / `mergeProps` to preserve reactivity.
- Return type must always be `JSX.Element`.
- **Inline arrow functions in JSX** are allowed only when they are a single expression with no branching, looping, or `await` (e.g., `onClose={() => setIsOpen(false)}`). Anything else must be a named handler declared in the component body.
- Components import shared static styles directly from `@/styles/sharedStyles` and read reactive theme state from `useTheme()`. Never pass `theme` or `sharedStyles` as a prop.
- Interactive elements must be semantic (`<button>`, `<a>`, `<input>`), never a clickable `<div>`. Icon-only buttons require an `aria-label`.

```tsx
// ✅ Good
import { type JSX } from 'solid-js';

import { useTheme } from '@/context/ThemeContext';
import { type ContainerTelemetry } from '@/types/containerTypes';

interface ContainerCardProps {
  container: ContainerTelemetry;
  onStop: (id: string) => void;
}

export function ContainerCard(props: ContainerCardProps): JSX.Element {
  const { sharedStyles } = useTheme();

  const handleStopClick = (): void => {
    props.onStop(props.container.id);
  };

  return (
    <div class={sharedStyles.card}>
      <h3 class={sharedStyles.sectionTitle}>{props.container.name}</h3>
      <button type="button" onClick={handleStopClick}>Stop</button>
    </div>
  );
}

// ❌ Bad — destructured props, anonymous arrow function, missing return type
export const ContainerCard = ({ container, onStop }: any) => (
  <div onClick={() => onStop(container.id)}>{container.name}</div>
);
```

### Modals

Modals are rendered declaratively using SolidJS's `<Show>` control flow — the parent owns visibility via a signal rather than passing a `visible` or `isOpen` prop. When `<Show>` evaluates to false, the modal unmounts and cleans up all internal signals and effects automatically.

- **Naming & location:** All modal components end with the `Modal` suffix (e.g., `ComposeDeployModal`, `MdnsConfigModal`) and live in `src/modals/`.
- **Props:** Must always expose `onClose: () => void` plus the domain data needed to operate. Never expose a `visible` or `isOpen` prop.
- **Dismissal:** Modals must always support closing via:
  - The modal's close button
  - Backdrop click (only when the click target is the backdrop itself, not a child)
  - The `Escape` key (`onCleanup` must remove the window keydown listener)
- **Accessibility:** The panel has `role="dialog"`, `aria-modal="true"`, and `aria-labelledby` pointing at the title. Focus moves into the modal on mount, is trapped while open (use the shared `useFocusTrap` hook), and returns to the previously focused element in `onCleanup`.

```tsx
// ✅ Parent
const [isDeployModalOpen, setIsDeployModalOpen] = createSignal<boolean>(false);

const handleDeployModalClose = (): void => {
  setIsDeployModalOpen(false);
};

<Show when={isDeployModalOpen()}>
  <ComposeDeployModal
    onClose={handleDeployModalClose}
    onDeployed={handleStackDeployed}
  />
</Show>
```

```tsx
// ✅ Modal skeleton
interface MdnsConfigModalProps {
  currentDomain: string;
  onClose: () => void;
}

export function MdnsConfigModal(props: MdnsConfigModalProps): JSX.Element {
  const { sharedStyles } = useTheme();
  const previouslyFocused: Element | null = document.activeElement;

  const handleKeydown = (event: KeyboardEvent): void => {
    if (event.key === 'Escape') {
      props.onClose();
    }
  };

  const handleBackdropClick = (event: MouseEvent): void => {
    if (event.target === event.currentTarget) {
      props.onClose();
    }
  };

  onMount((): void => {
    window.addEventListener('keydown', handleKeydown);
  });

  onCleanup((): void => {
    window.removeEventListener('keydown', handleKeydown);
    if (previouslyFocused instanceof HTMLElement) {
      previouslyFocused.focus();
    }
  });

  return (
    <div class={sharedStyles.modalBackdrop} onClick={handleBackdropClick}>
      <div
        class={sharedStyles.modalPanel}
        role="dialog"
        aria-modal="true"
        aria-labelledby="mdns-config-title"
      >
        <h2 id="mdns-config-title" class={sharedStyles.modalTitle}>mDNS Configuration</h2>
        <button
          type="button"
          class={sharedStyles.modalCloseButton}
          aria-label="Close"
          onClick={props.onClose}
        >
          ×
        </button>
      </div>
    </div>
  );
}
```

### Reactivity & State

- Prefer local `createSignal` for primitive UI state and `createStore` for nested reactive objects (such as live SSE container maps).
- Only lift state to a Context (`ClusterContext`, `TelemetryContext`) when two or more distant modules genuinely share it.
- **Never store derived data in a signal.** Use `createMemo` or standard derived functions instead.
- Separate SSE and HTTP data-fetching logic from UI components. All network and `EventSource` subscriptions live in `services/` or custom reactive primitives in `hooks/`.
- **SSE hooks** (e.g., `useTelemetryStream`) own the `EventSource` lifecycle: open on mount, close in `onCleanup`, pass every incoming frame through a type guard before it touches a store, and drop (and, in development, log) frames that fail the guard. The browser reconnects automatically on network errors; the hook only reconnects manually (after `SSE_RECONNECT_DELAY_MS`) when `readyState` is `CLOSED`.

### Styles & Theming

All styling flows through one pipeline: **tokens → shared classes → typed role map (`sharedStyles`)**. Theme state lives in `useTheme()`. Components never see raw colors or spacing values.

#### The four theme files

| File                                | Responsibility                                                                                                              |
| ----------------------------------- | --------------------------------------------------------------------------------------------------------------------------- |
| `styles/tokens.css`                 | CSS custom properties only. Semantic names (`--color-surface`, `--space-md`, `--radius-card`), never raw palette names.     |
| `styles/sharedStyles.module.css`    | Every shared class, written exclusively in terms of tokens. camelCase class names (`.card`, `.nodeStatusBadge`).            |
| `styles/sharedStyles.ts`            | A typed, `as const` map from role names to the CSS Module class strings. This is the only file components import styles from. |
| `context/ThemeContext.tsx`          | Provides `useTheme()`; owns the active theme mode and applies it to the document.                                           |

```css
/* tokens.css — dark is the default; light overrides by attribute */
:root,
:root[data-theme='dark'] {
  --color-surface: #1e293b;
  --color-text: #e2e8f0;
  --space-md: 16px;
  --radius-card: 8px;
}

:root[data-theme='light'] {
  --color-surface: #ffffff;
  --color-text: #0f172a;
}
```

```ts
// sharedStyles.ts
import styles from './sharedStyles.module.css';

/** Role-named class strings backed by sharedStyles.module.css. */
export const sharedStyles = {
  card: styles.card,
  sectionTitle: styles.sectionTitle,
  nodeStatusBadge: styles.nodeStatusBadge,
  dangerActionButton: styles.dangerActionButton,
} as const;

export type SharedStyleName = keyof typeof sharedStyles;
```

#### `useTheme()` contract

```ts
interface ThemeContextValue {
  readonly mode: Accessor<ThemeMode>;         // reactive — always call mode()
  readonly setMode: (mode: ThemeMode) => void;
  readonly applyServerDefault: (mode: ThemeMode) => void;
}
```

- Switching themes sets `data-theme` on `<html>`; CSS variables do the rest. No component re-renders and no class-name swapping are needed, which is why components import the static `sharedStyles` map directly from `@/styles/sharedStyles`.
- `mode` is an accessor. Call `mode()` inside JSX or a tracked scope; never copy its value into a plain `const` at component setup.
- Components never read tokens from JavaScript. If a computed style needs a token, use `var(--token)` in the style string.
- **No hardcoded colors anywhere in components or CSS Modules.** Spacing and sizing come from tokens. Raw `px` is allowed only for `1px` borders and dynamic runtime values.

#### Tier 1 — `sharedStyles` (Always Preferred)

Styles used in more than one place must live in `sharedStyles.module.css` and be exposed through `sharedStyles.ts`. Never redefine common patterns (cards, page headers, status pills, primary buttons) locally.

```tsx
// ✅ Good
import { sharedStyles } from '@/styles/sharedStyles';
<div class={sharedStyles.card}>...</div>

// ❌ Bad — duplicates card styling locally
<div style={{ "border-radius": "8px", padding: "16px", background: "#1e293b" }}>...</div>
```

#### Tier 2 — Component CSS Modules (`ComponentName.module.css`)

Use a co-located CSS Module only when a component has multiple unique, layout-specific styles that would clutter JSX if written inline.

- A style defined in one component's `.module.css` must never be duplicated in another's — promote it to `sharedStyles`.
- Reference semantic tokens (`var(--space-md)`, `var(--color-surface)`) rather than hardcoded hex codes or pixel values.
- Import as `styles` and reference by camelCase name: `class={styles.layoutGrid}`.

#### Tier 3 — Inline `style` (One-Off Adjustments)

Use inline `style` objects only for single-element, one-off layout tweaks (e.g., a unique margin offset) or dynamic runtime values (e.g., a progress bar `width: ${props.container.cpu_percent}%`).

#### Style Naming Conventions

Use `camelCase` in TypeScript and CSS Modules. Names must describe **role**, not appearance:

| ✅ Good (role-based) | ❌ Bad (appearance-based) |
| -------------------- | ------------------------- |
| `telemetryGrid`      | `threeColumnBox`          |
| `dangerActionButton` | `redButton`               |
| `nodeStatusBadge`    | `greenPill`               |

---

## 4. Go (Backend)

### Package & Naming Conventions

- Keep packages small, flat, and domain-oriented (`internal/docker`, `internal/mdns`, `internal/compose`, `internal/api`). Avoid generic catch-all packages like `utils` or `helpers`.
- Follow idiomatic Go naming: `CamelCase` for exported identifiers, `camelCase` for unexported identifiers (including constants — no `UPPER_SNAKE_CASE` in Go). Acronyms remain all-caps (`MDNSRegistry`, `SSEBroker`, `HTTPServer`, `DockerClient`).
- Interfaces should be small (1–3 methods) and defined by the consumer package, not the producer. For example, `internal/api` defines the `ComposeDeployer` interface that `internal/compose` satisfies.

### HTTP Handlers & Services

- HTTP handlers (`internal/api`) must only handle transport concerns: decoding JSON, validating inputs, calling a domain service, and writing HTTP responses.
- Business logic (invoking `docker compose`, mutating the `MDNSRegistry`, querying Docker stats) lives strictly in domain service structs.
- Always pass `r.Context()` down into Docker SDK calls and `exec.CommandContext` so aborted client requests cancel underlying OS and Docker work immediately.
- Every request body is size-limited with `http.MaxBytesReader` and decoded with `DisallowUnknownFields`.
- Request structs expose a `Validate() error` method. Its error messages are written to be shown to the client; nothing else is.

```go
const maxDeployBodyBytes = 1 << 20 // 1 MiB; compose files are small, so oversized bodies are abuse

// HandleDeploy decodes a DeployRequest, delegates to the compose service, and writes the result.
func (h *AppHandler) HandleDeploy(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, maxDeployBodyBytes)

	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()

	var req DeployRequest
	if err := decoder.Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON payload")
		return
	}

	if err := req.Validate(); err != nil {
		writeError(w, http.StatusUnprocessableEntity, err.Error())
		return
	}

	if err := h.composeSvc.Deploy(r.Context(), req); err != nil {
		writeServiceError(w, r, err)
		return
	}

	writeJSON(w, http.StatusCreated, map[string]string{"status": "deployed"})
}
```

### Concurrency & SSE Telemetry

- **Protect shared state:** Any struct accessed across HTTP goroutines (such as `MDNSRegistry` or the SSE client map) must synchronize mutations using `sync.RWMutex`.
- **Single-listener mDNS:** Never instantiate more than one `mdns.Server` on UDP port `5353`. All `.local` updates must flow through the centralized `MDNSRegistry`.
- **Non-blocking SSE fan-out:** When broadcasting telemetry to connected browsers, use buffered channels with a `select` + `default` drop clause so a slow or disconnected browser tab never blocks the telemetry loop for other clients. Dropping is safe because every frame is a full snapshot, not a delta.
- **Broker owns channel lifecycle:** Only the `SSEBroker` creates and closes client channels, and it closes them while holding its mutex. `Subscribe` returns the channel plus an `unsubscribe` function; handlers `defer` it. Handlers never close channels.
- **Handler loop:** An SSE handler selects on `r.Context().Done()`, the client channel, and a 15-second heartbeat ticker (writing an SSE comment line, `: keepalive`). It sends the current snapshot immediately on connect, sets `Content-Type: text/event-stream`, and flushes after every write. There is no `Last-Event-ID` replay.

### Error Handling & Security

- Never ignore returned errors (`_ = ...` is forbidden except for deferred `Close()` calls on read-only bodies).
- Wrap errors with context using `fmt.Errorf("failed to register mdns domain %s: %w", domain, err)`.
- Domain packages expose sentinel errors (`ErrNotFound`, `ErrInvalidInput`, `ErrConflict`). `writeServiceError` maps them with `errors.Is` / `errors.As` to `404`, `422`, and `409`. Anything unrecognized becomes a `500` with the fixed message `"internal error"`; the real error is logged server-side.
- Never expose raw OS paths, internal stack traces, or Docker socket proxy internals in HTTP `500` responses.
- **Socket Proxy Mandate:** All Docker SDK clients and `docker compose` subprocesses must explicitly target the restricted loopback proxy rather than mounting `/var/run/docker.sock`. The address comes from config (`HOMESTEAD_DOCKER_HOST`, default `tcp://127.0.0.1:2375`), and startup fails if the value is a `unix://` socket or a non-loopback host.

### Compose Deployment Policy

Deploying a user-supplied compose file is a privileged operation: the socket proxy limits the Docker API surface, but the YAML itself can still request host-level access. `internal/compose` therefore validates every file **before** execution, using an allowlist approach (parse into a typed struct; unknown service keys are rejected).

Reject, at minimum:

- `privileged: true`, `pid: host`, `ipc: host`, `network_mode: host`
- `cap_add` entries outside a small explicit allowlist, and any `devices` or `security_opt`
- Bind mounts whose source is outside `<DATA_DIR>/apps/<app_name>/`, and any mount of the Docker socket
- an `app_name`, `domain`, or `server_name` that fails its format check (lowercase DNS-label characters only), or a `port` outside `1–65535`
- unknown Compose service keys
- Compose `ports` entries that publish to anything other than the configured TCP port on `127.0.0.1`

Every denied key has a test (see [Testing](#8-testing)). Policy changes are called out explicitly in the commit message.

### Configuration & Logging

- All environment configuration is read **once**, at startup, into a typed `Config` struct in `internal/config`, with defaults and validation. No `os.Getenv` anywhere else.
- Use `log/slog` with the JSON handler. Every request gets a request ID via middleware, included on every log line it produces.
- Never log request bodies, compose contents, or environment values; they may contain secrets.

---

## 5. File & Folder Structure

```text
homestead/
  frontend/
    src/
      components/         # Presentational building blocks (StatusBadge.tsx)
      modules/            # Feature-level composites that use hooks/context (ContainerGridModule.tsx)
      modals/             # Modal dialogs (ComposeDeployModal.tsx)
      pages/              # Route-level entry views (DashboardPage.tsx, SettingsPage.tsx)
      templates/          # Reusable layout shells (ApplianceShellTemplate.tsx)
      hooks/              # Custom reactive primitives (useTelemetryStream.ts, useFocusTrap.ts)
      services/           # Typed fetch & SSE wrappers (containerService.ts)
      context/            # SolidJS Context providers (ThemeContext.tsx)
      types/              # Wire interfaces & type guards (containerTypes.ts)
      styles/
        tokens.css              # CSS custom properties (colors, spacing, typography)
        sharedStyles.module.css # Shared classes, built from tokens only
        sharedStyles.ts         # Typed role → class map
        layout.ts               # Breakpoint constants (BREAKPOINTS); reactive logic lives in hooks/
      utils/              # Pure stateless functions & form validators (typeGuards.ts)

  backend/
    cmd/
      homestead-manager/  # Main binary entrypoint (main.go)
    internal/
      api/                # HTTP router, middleware, REST/SSE handlers, SSEBroker
      compose/            # Compose file parsing, policy validation, and execution
      config/             # Typed environment configuration
      docker/             # Docker SDK client & telemetry collector
      mdns/               # Thread-safe hashicorp/mdns registry
      system/             # Bootstrap state, hostname, and cluster config
```

### Components vs Modules vs Modals

| Layer        | May do                                                                              | May not do                                                              |
| ------------ | ----------------------------------------------------------------------------------- | ----------------------------------------------------------------------- |
| `components` | Render from props, emit events via callback props, call `useTheme()`                | Call `services/`, open `EventSource`, read any context except theme    |
| `modules`    | Compose components, consume hooks and contexts, trigger service calls via hooks      | Define routes, or contain reusable atoms (extract to `components/`)    |
| `modals`     | Follow module rules, plus the [Modals](#modals) contract                            | Own their own visibility                                                |
| `pages`      | Compose modules and templates, own route-level state                                | Contain reusable UI                                                     |

If a component needs data it doesn't receive through props, it is a module.

### File Naming Conventions

| Construct       | Convention / Suffix | Example                     |
| --------------- | ------------------- | --------------------------- |
| Pages           | `Page.tsx`          | `DashboardPage.tsx`         |
| Modules         | `Module.tsx`        | `ComposeSandboxModule.tsx`  |
| Page templates  | `Template.tsx`      | `SettingsShellTemplate.tsx` |
| Modals          | `Modal.tsx`         | `MdnsConfigModal.tsx`       |
| Reactive hooks  | `use` prefix        | `useTelemetryStream.ts`     |
| Services        | `Service.ts`        | `composeService.ts`         |
| Type files      | `Types.ts`          | `containerTypes.ts`         |
| Frontend tests  | `.test.ts(x)`       | `typeGuards.test.ts`        |
| Go test files   | `_test.go`          | `registry_test.go`          |

### Type & Contract Conventions

- Every JSON payload crossing the Go ↔ SolidJS boundary must have a matching TypeScript `interface` in `frontend/src/types/` and a Go struct with explicit `json:"snake_case"` tags in `backend/internal/`. **Property names match exactly on both sides.**
- Keep the Go backend as the authoritative runtime validator; keep frontend validation lightweight using native TypeScript type guards for untrusted boundaries (such as `JSON.parse` on incoming SSE frames) and focused input validators in `utils/` for user forms.
- Document every exported interface and type guard with JSDoc.

```go
// DeployRequest is the JSON payload accepted by POST /api/apps.
type DeployRequest struct {
	AppName string `json:"app_name"`
	Compose string `json:"compose"`
	Domain  string `json:"domain"`
	Port    int    `json:"port"`
}
```

```ts
// frontend/src/types/containerTypes.ts

/**
 * Payload sent to the Go backend to deploy a new Docker Compose stack.
 * Mirrors DeployRequest in backend/internal/api.
 */
export interface DeployAppRequest {
  readonly app_name: string;
  readonly compose: string;
  readonly domain: string;
  readonly port: number;
}

/**
 * Narrows an unknown value to a ContainerStatus.
 * @param value - Candidate value from a parsed payload.
 * @returns True if the value is one of CONTAINER_STATUSES.
 */
function isContainerStatus(value: unknown): value is ContainerStatus {
  return typeof value === 'string' && (CONTAINER_STATUSES as readonly string[]).includes(value);
}

/**
 * Runtime type guard for incoming SSE telemetry frames.
 * @param data - Parsed JSON payload from the EventSource stream.
 * @returns True if the payload matches ContainerTelemetry.
 */
export function isContainerTelemetry(data: unknown): data is ContainerTelemetry {
  return (
    isRecord(data) &&
    typeof data.id === 'string' &&
    typeof data.name === 'string' &&
    typeof data.app_name === 'string' &&
    isContainerStatus(data.status) &&
    typeof data.cpu_percent === 'number' &&
    typeof data.memory_bytes === 'number' &&
    typeof data.network_rx_bytes === 'number' &&
    typeof data.network_tx_bytes === 'number'
  );
}
```

```ts
// frontend/src/utils/typeGuards.ts

/**
 * Narrows an unknown value to a plain object with unknown property values.
 * @param value - Candidate value.
 * @returns True if the value is a non-null object.
 */
export function isRecord(value: unknown): value is Record<string, unknown> {
  return typeof value === 'object' && value !== null;
}
```

### General Rules

- **No barrel `index.ts` files** unless a directory has 5 or more exports that are always consumed together.
- All custom hooks live in `frontend/src/hooks/` — never co-locate hooks inside component folders.
- `pages/` components must not contain reusable UI — extract repeating patterns into `components/` or `modules/`.

---

## 6. Imports

### TypeScript
- Use `@/` path aliases (configured in `tsconfig.json`) for cross-module imports.
- Use relative imports (`./`) only for sibling files or co-located CSS modules.
- Group imports in this order, separated by a blank line:
  1. SolidJS core & third-party packages (`solid-js`, `solid-js/store`)
  2. Internal `@/` imports (`@/services/...`, `@/types/...`)
  3. Relative imports (`./ContainerCard.module.css`)

### Go
- Group imports into standard blocks separated by a blank line (enforced by `goimports -local homestead`):
  1. Standard library (`context`, `net/http`, `sync`)
  2. Third-party packages (`github.com/docker/docker/client`, `github.com/hashicorp/mdns`)
  3. Internal project packages (`homestead/internal/mdns`)

---

## 7. Comments & Documentation

- Write comments to explain **why**, not **what**.
- **TypeScript:** Document exported APIs and named internal functions/components with JSDoc. Describe non-exported types when their role is not obvious from their name.
- **Go:** Every exported type, function, and package must have a standard Go doc comment starting with the identifier's name (`// MDNSRegistry manages dynamic .local service announcements...`). Document non-exported functions and types with the same `// Name ...` comment style so `go doc` and Go IDE tooling can display their purpose.
- Never leave `TODO` or `FIXME` comments in committed code without a linked issue or phase marker (e.g., `// TODO(Phase-2): verify Ed25519 manifest signature`).
- Delete commented-out code before committing.

---

## 8. Testing

- **Frontend:** Vitest, with `@solidjs/testing-library` for components, modules, and modals. Test files sit next to the file under test (`typeGuards.test.ts`).
- **Go:** table-driven tests, run with `-race`. Fake collaborators by implementing the consumer-defined interface in the test file; do not mock the Docker SDK directly.
- **Must be tested** (no exceptions):
  - Every type guard, with at least one valid payload and one failing case per field
  - Every `utils/` form validator
  - Every denied key in the compose policy
  - `MDNSRegistry` and `SSEBroker` under concurrent access (`-race`)
  - Modal dismissal paths (close button, backdrop, Escape) and listener cleanup
- No numeric coverage target. Untested code in the list above blocks merge; elsewhere, use judgment.

---

## 9. Tooling & CI

A rule that isn't enforced will drift, so the strictness described in this guide is backed by tooling and checked in CI. A failing check blocks merge.

**Frontend**
- `tsconfig.json`: `strict`, `noUncheckedIndexedAccess`, `exactOptionalPropertyTypes`, `noImplicitReturns`.
- ESLint with `typescript-eslint` (strict, type-checked) and `eslint-plugin-solid`. Enable at least `no-explicit-any`, `explicit-function-return-type`, `explicit-module-boundary-types`, `no-non-null-assertion`, and `solid/no-destructure`. Disabling a rule requires a written reason in the comment.
- Prettier for formatting.

**Backend**
- `gofmt` and `goimports -local homestead`.
- `golangci-lint` with `errcheck`, `govet`, `staticcheck`, `gosec`, and `revive` (exported-comment rules).
- `go test -race ./...`

**CI** runs `tsc --noEmit`, ESLint, Prettier check, Vitest, `golangci-lint`, and `go test -race` on every push.

---

## 10. Git & Commits

- Keep commits atomic and scoped to a single feature, fix, or refactor.
- Use Conventional Commits (`feat:`, `fix:`, `refactor:`, `docs:`, `chore:`, `test:`) so changelog generation and phase tracking remain clean.
- Never commit generated build artifacts (`dist/`, compiled binaries) or local sandbox data (`/tmp/appliance-dev/`).
