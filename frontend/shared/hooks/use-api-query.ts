import {useCallback, useEffect, useRef, useState} from "react"
type APIOptions = RequestInit & {environment?: string}

type Request = <T>(path: string, input?: APIOptions) => Promise<T>

/** A feature-owned query that cancels on identity/visibility changes. */
export function useAPIQuery<T>(request: Request, path: string, environment: string, active = true, interval = 0) {
  const [state, setState] = useState<{key: string; data?: T; error: string; loading: boolean}>({key: "", error: "", loading: true})
  const [revision, setRevision] = useState(0)
  const requestRef = useRef(request)
  requestRef.current = request
  const key = `${environment}:${path}`
  const reload = useCallback(() => setRevision(value => value + 1), [])
  // biome-ignore lint/correctness/useExhaustiveDependencies: Explicit reload advances revision to cancel and replace the current request while retaining its resource identity.
  useEffect(() => {
    if (!active) return
    let disposed = false
    let timer: ReturnType<typeof setTimeout> | undefined
    const controller = new AbortController()
    const load = async () => {
      setState(current => ({key, data: current.key === key ? current.data : undefined, error: current.key === key ? current.error : "", loading: !current.data || current.key !== key}))
      try {
        const data = await requestRef.current<T>(path, {environment, signal: controller.signal})
        if (!disposed) setState({key, data, error: "", loading: false})
      } catch (error) {
        if (!disposed && !controller.signal.aborted) setState(current => ({key, data: current.key === key ? current.data : undefined, loading: false, error: error instanceof Error ? error.message : String(error)}))
      }
      if (!disposed && interval) timer = setTimeout(() => void load(), interval)
    }
    void load()
    return () => {disposed = true; controller.abort(); clearTimeout(timer)}
  }, [active, environment, interval, key, path, revision])
  return {...(state.key === key ? state : {data: undefined, error: "", loading: true}), reload}
}
