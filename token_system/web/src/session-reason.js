// Why the login page is being shown. The reason travels as `?reason=` on the
// login URL (never in sessionStorage: batch 2D keeps the compliance surface
// of decision D1 unchanged).
export const LOGOUT_REASONS = {
  // first navigation of a page load that found no session: a refresh, a new
  // tab, or a bookmark. The session is ended on purpose (decision D1).
  refresh: '页面已刷新或重新打开，登录状态已结束，请重新登录。',
  // the server answered 401: SESSION_TTL ran out or the session was revoked
  expired: '登录已过期，或已在别处退出，请重新登录。',
  // VITE_IDLE_TIMEOUT_MIN reached
  idle: '长时间没有操作，已自动退出登录，请重新登录。',
  // another tab of this browser logged in or refreshed, which ends the shared session
  other_tab: '你在其他窗口登录或刷新了页面，当前窗口已退出登录。',
}

export function reasonText(reason) {
  return typeof reason === 'string' && Object.hasOwn(LOGOUT_REASONS, reason) ? LOGOUT_REASONS[reason] : ''
}
