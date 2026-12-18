export interface State {
  state: "no_data" | "locked" | "needs_owner" | "signed_out" | "signed_in";
  person?: { id: string; login_name: string; locale: string };
  /** Only in the answer to unlocking an instance without owner. */
  setup_token?: string;
}

export interface Settings {
  locale: string;
  time_zone: string;
  currency: string;
  fiscal_year_start_month: number;
}

export interface SpaceDetails {
  name: string;
  currency: string;
  fiscal_year_start_month: number;
}

export interface Space extends SpaceDetails {
  id: string;
  kind: "private" | "shared";
  version: number;
  role: "owner" | "editor" | "viewer";
}

export interface Owner {
  setup_token: string;
  login_name: string;
  password: string;
  settings: Settings;
}

/** Carries an error code of the server, or "network". */
export class ApiError extends Error {
  readonly code: string;

  constructor(code: string) {
    super(code);
    this.code = code;
  }
}

async function call(method: string, path: string, body?: unknown): Promise<unknown> {
  let response: Response;
  try {
    response = await fetch(`/api/v1/${path}`, {
      method,
      ...(body === undefined
        ? {}
        : { body: JSON.stringify(body), headers: { "Content-Type": "application/json" } }),
    });
  } catch {
    throw new ApiError("network");
  }
  if (response.status === 204) return undefined;
  const result = (await response.json().catch(() => ({}))) as { error?: { code?: string } };
  if (!response.ok) throw new ApiError(result.error?.code ?? "internal");
  return result;
}

export const api = {
  state: () => call("GET", "session") as Promise<State>,
  signIn: (login_name: string, password: string) =>
    call("POST", "session", { login_name, password }) as Promise<State>,
  currencies: () => call("GET", "currencies") as Promise<string[]>,
  prepare: (setup_token: string, passphrase: string) =>
    call("POST", "setup/prepare", { setup_token, passphrase }) as Promise<{ recovery_key: string }>,
  finish: (owner: Owner, confirmation: string) =>
    call("POST", "setup/finish", { ...owner, confirmation }) as Promise<State>,
  createOwner: (owner: Owner) => call("POST", "owner", owner) as Promise<State>,
  unlock: (passphrase: string) => call("POST", "unlock", { passphrase }) as Promise<State>,
  settings: () => call("GET", "settings") as Promise<Settings>,
  saveSettings: (settings: Settings) => call("PUT", "settings", settings) as Promise<Settings>,
  spaces: () => call("GET", "spaces") as Promise<Space[]>,
  createSpace: (kind: string, details: SpaceDetails) =>
    call("POST", "spaces", { kind, ...details }) as Promise<Space>,
  updateSpace: ({ id, version }: Space, details: SpaceDetails) =>
    call("PUT", `spaces/${id}`, { version, ...details }) as Promise<Space>,
  signOut: (everywhere: boolean) => call("DELETE", everywhere ? "sessions" : "session"),
};
