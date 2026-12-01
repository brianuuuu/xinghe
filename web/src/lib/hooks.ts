import { useCallback, useEffect, useRef, useState } from 'react'
import { all, api, fetchMarkdown } from './api'

export const errorText = (error: unknown) => error instanceof Error ? error.message : '操作失败'
type ReadResult<T> = { key: string; data?: T; error?: string }

function useRead<T>(key: string, refresh: number, load: (key: string, signal: AbortSignal) => Promise<T>) {
  const [result, setResult] = useState<ReadResult<T>>()
  const [retry, setRetry] = useState(0)
  useEffect(() => {
    if (!key) return
    const controller = new AbortController()
    load(key, controller.signal).then(
      data => { if (!controller.signal.aborted) setResult({ key, data }) },
      error => { if (!controller.signal.aborted) setResult({ key, error: errorText(error) }) },
    )
    return () => controller.abort()
  }, [key, refresh, retry, load])
  const current = key && result?.key === key ? result : undefined
  return { data: current?.data, error: current?.error, loading: Boolean(key && !current), retry: () => setRetry(n => n + 1) }
}
const get = <T,>(key: string, signal: AbortSignal) => api<T>(key, 'GET', undefined, signal)
export const useGet = <T,>(path: string, epoch: number) => useRead<T>(path, epoch, get)
export const useList = <T,>(path: string, epoch: number) => useRead<T[]>(path, epoch, all)
export const useMarkdown = (revisionId: string) => useRead(revisionId, 0, fetchMarkdown)

export function useAction() {
  const locked = useRef(false)
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const run = useCallback(async (action: () => Promise<void>) => {
    if (locked.current) return
    locked.current = true
    setBusy(true)
    setError('')
    try {
      await action()
    } catch (error) {
      setError(errorText(error))
    } finally {
      locked.current = false
      setBusy(false)
    }
  }, [])
  return { busy, error, run }
}

export type Refresh = () => void
