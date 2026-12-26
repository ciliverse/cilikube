import { version } from '../../package.json'

export const APP_VERSION = version
export const APP_REPO_URL = 'https://github.com/ciliverse/cilikube'

/** Display form: always `vX.Y.Z`. */
export function formatAppVersion(v: string = APP_VERSION): string {
  const t = v.trim() || APP_VERSION
  return t.startsWith('v') ? t : `v${t}`
}
