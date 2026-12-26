const BOOT_SESSION_KEY = 'cilikube_boot_done'

export function shouldShowBootScreen(): boolean {
  if (typeof window === 'undefined') return false
  if (sessionStorage.getItem(BOOT_SESSION_KEY)) return false
  if (window.location.pathname.startsWith('/login/oauth/callback')) return false
  // Opt-out: ?boot=0 or localStorage cilikube_boot=0
  try {
    const params = new URLSearchParams(window.location.search)
    if (params.get('boot') === '0' || localStorage.getItem('cilikube_boot') === '0') {
      sessionStorage.setItem(BOOT_SESSION_KEY, '1')
      return false
    }
  } catch {
    /* ignore */
  }
  try {
    if (localStorage.getItem('cilikube_token')) return false
  } catch {
    /* ignore */
  }
  return true
}

export function markBootDone() {
  try {
    sessionStorage.setItem(BOOT_SESSION_KEY, '1')
  } catch {
    /* ignore */
  }
}
