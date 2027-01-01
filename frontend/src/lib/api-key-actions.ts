import { rpc } from "./rpc"

/** Scoped credentials for site APIs; the full key is only returned once, when it is created. */
export type ApiKeyScope = "read" | "ingest" | "all"
export type ApiKey = { id: number; name: string; domain: string; hint: string; scope?: ApiKeyScope; createdAt: number; lastUsedAt: number }
export const apiKeysFn = () => rpc<{ keys: ApiKey[] }>("/api/api-keys")
export const createApiKeyFn = (data: { domain: string; name: string; scope?: ApiKeyScope }) => rpc<{ key: string; scope?: ApiKeyScope }>("/api/api-keys", "POST", data)
export const removeApiKeyFn = (id: number) => rpc("/api/api-keys/" + id, "DELETE")
