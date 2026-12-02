export interface Issue {
  id: string
  connection_id: string
  external_id: string
  identifier: string
  title: string
  description: string
  url: string
  status: string
  remote_status: string
  priority?: number
  assignees: {id: string; name: string; url?: string}[]
  labels: {id: string; name: string; color?: string}[]
  created_at: string
  updated_at: string
  synced_at: string
  available: boolean
  metadata: Record<string, unknown>
}
export interface IssueComment {
  id: string
  body: string
  author: {id: string; name: string}
  created_at: string
  url?: string
}
export interface IssueSyncState {
  connection_id: string
  scope_id: string
  status: string
  last_synced_at: string
  error?: string
}
export interface IssueConnection {id: string; provider_id: string; name: string; enabled: boolean; allow_write: boolean}
