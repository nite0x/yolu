export const kinds = ["project", "conversation"] as const
export type Kind = typeof kinds[number]
export type Identity = {kind: Kind; id: string; environment: string}
export type Snapshot = {route: string; environment: string; conversation?: {selected?: string}}

const recentKey = "workhub:recent-search-resources:v1"
export const identity = ({ kind, environment, id }: {kind: string; environment: string; id: string}) => JSON.stringify([kind, environment, id])
export function readRecent(): string[] {
  try {
    const saved = JSON.parse(localStorage.getItem(recentKey) || "null")
    if (Array.isArray(saved)) return saved.filter(key => typeof key === "string").slice(0, 12)
    const previous = JSON.parse(localStorage.getItem("workhub:recent-resources:v1") || "null")
    return (["project"] as const).flatMap(kind => {
      if (!Array.isArray(previous?.[kind])) return []
      return previous[kind].slice(0, 6).flatMap((entry: string) => {
        try {
          const [environment, id] = JSON.parse(entry)
          return typeof environment === "string" && typeof id === "string" ? [identity({ kind, environment, id })] : []
        } catch { return [] }
      })
    })
  } catch { return [] }
}

function snapshotIdentity(snapshot: Snapshot): Identity | undefined {
  const resource = snapshot.route.match(/^\/(projects)\/([\w-]+)(?=$|[/?])/)
  if (resource) return { kind: "project", id: resource[2], environment: snapshot.environment }
  if (snapshot.route !== "/sessions" || !snapshot.conversation?.selected) return
  let id = snapshot.conversation.selected
  let environment = snapshot.environment
  try {
    const pair = JSON.parse(id)
    if (Array.isArray(pair) && pair.length === 2 && pair.every(value => typeof value === "string")) [environment, id] = pair
  } catch { /* Local conversation IDs are plain strings. */ }
  return { kind: "conversation", environment, id }
}

export function rememberSearchResource(snapshot: Snapshot, recent: string[]): string[] {
  const resource = snapshotIdentity(snapshot)
  if (!resource) return recent
  const key = identity(resource)
  if (recent[0] === key) return recent
  const next = [key, ...recent.filter(item => item !== key)].slice(0, 12)
  try { localStorage.setItem(recentKey, JSON.stringify(next)) } catch { /* Keep recent items in memory. */ }
  return next
}
