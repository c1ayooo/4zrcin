import { useEffect } from 'react'
import { projectID } from './api.ts'
import { useSessionState } from './session-state.ts'
import type { RuntimeToolsResponse } from './types.ts'

/** What the host catalog reads as before a project is chosen: no request is made. */
export const NO_HOST_CATALOG: RuntimeToolsResponse = { state: 'unavailable', commands: [], checked_at: '' }

/**
 * The project the instance 应用目录 reads project-scoped catalogs for (the
 * tool catalog and the host's `/skill:` commands live under /p/<项目>/api/…;
 * the instance face has no such routes). In a project shell the project is
 * fixed; on the instance page the operator picks it once and both tabs share
 * it. A bookmark that names one (`?project=`, the project shell's old 工具箱
 * link) wins over the remembered choice.
 */
export function useAppsProject(): [string, (id: string) => void] {
  const current = projectID()
  const fromURL = typeof window === 'undefined' ? '' : (new URLSearchParams(window.location.search).get('project') ?? '')
  const [picked, setPicked] = useSessionState<string>('apps.project', '')
  useEffect(() => {
    if (fromURL && fromURL !== picked) setPicked(fromURL)
    // Only a new ?project= re-points the page.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [fromURL])
  return [current || fromURL || picked, setPicked]
}
