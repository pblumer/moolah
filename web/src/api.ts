export interface State {
  state: "no_data" | "needs_owner" | "signed_out" | "signed_in";
  person?: { id: string; login_name: string };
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
  createOwner: (setup_token: string, login_name: string, password: string) =>
    call("POST", "owner", { setup_token, login_name, password }) as Promise<State>,
  signOut: (everywhere: boolean) => call("DELETE", everywhere ? "sessions" : "session"),
};
