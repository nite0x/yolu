export interface IssueProvider {
  id: string
  name: string
  version: string
  protocol_version: number
  capabilities: string[]
  configuration?: ConfigurationSchema
  external?: boolean
}
export interface ConfigurationSchema {
  type?: string
  title?: string
  description?: string
  properties?: Record<string, ConfigurationProperty>
  required?: string[]
}
export interface ConfigurationProperty {
  type?: string
  title?: string
  description?: string
  enum?: (string | number)[]
  default?: string | number | boolean
}
export interface IssueConnection {
  id: string
  provider_id: string
  name: string
  credential_ref?: string
  enabled: boolean
  allow_write: boolean
  sync_interval_seconds: number
  config: Record<string, unknown>
  created_at: string
  updated_at: string
}
export interface IssueScope {
  id?: string
  connection_id?: string
  external_id: string
  name: string
  kind: string
  enabled?: boolean
}
export interface IssueSyncState {
  connection_id: string
  scope_id: string
  status: string
  last_synced_at: string
  error?: string
}
export interface IssuePlugin {
  id: string
  name: string
  version: string
  manifest_path: string
  available: boolean
  error?: string
  capabilities: string[]
}
export interface SourceInventory {
  providers: IssueProvider[]
  connections: IssueConnection[]
  scopes: IssueScope[]
  syncStates: IssueSyncState[]
  plugins: IssuePlugin[]
}
export function scopeIdentity(scope: Pick<IssueScope, "external_id" | "kind">): string {
  return JSON.stringify([scope.kind, scope.external_id])
}
export function configurationDefaults(provider: IssueProvider | undefined): Record<string, unknown> {
  return Object.fromEntries(
    Object.entries(provider?.configuration?.properties || {})
      .filter(([, property]) => property.default !== undefined)
      .map(([key, property]) => [key, property.default]),
  )
}
export function validSyncInterval(value: string): boolean {
  const interval = Number(value)
  return (
    /^\d+$/.test(value) &&
    Number.isSafeInteger(interval) &&
    (interval === 0 || interval >= 30) &&
    interval <= 86400
  )
}
