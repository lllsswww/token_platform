import { createApp } from 'vue'
import { createRouter, createWebHistory } from 'vue-router'
import App from './App.vue'
import { routes } from './routes'
import { api, abortRouteRequests } from './api'
import { useToast } from './composables/useToast'
import { session, clearSession, hasAny, setLoginSurface, entryMatchesSession } from './auth'
import { ensureSession } from './boot'
import { dropPhoneOnLoad, guardLoginRedirect, installSessionFlow } from './session-flow'
import { installReauthHooks } from './composables/useReauth'
import { firstAllowedPath, menuVisible, pageByPath } from './ui-registry'
import './styles.css'

const router = createRouter({
  history: createWebHistory(),
  routes,
})

router.beforeEach(async (to, from) => {
  // Leaving a page: drop the GETs it still has in flight (a query-only change
  // such as ?section= stays on the same page and keeps them).
  if (from.path !== to.path) abortRouteRequests()
  await ensureSession()
  if (to.meta.login) setLoginSurface(to.meta.login)
  const withoutPhone = dropPhoneOnLoad(to, from)
  if (withoutPhone) return withoutPhone
  if (to.meta.public) {
    if (to.meta.login && session.user) {
      if (!entryMatchesSession(to.meta.login)) {
        try {
          await api.logout()
        } catch {
          /* still show this entrance */
        }
        clearSession()
        session.loaded = true
        return true
      }
      if (session.mustChangePassword) return { path: '/account/password' }
      if (typeof to.query.invite === 'string' && to.query.invite) {
        return { path: '/account/invites', query: { code: to.query.invite } }
      }
      return { path: firstAllowedPath() }
    }
    return true
  }
  if (!session.user) {
    return guardLoginRedirect(to, from)
  }
  if (session.mustChangePassword && to.path !== '/account/password') {
    return { path: '/account/password' }
  }
  if (!session.mustChangePassword && to.path === '/account/password') {
    return { path: '/home' }
  }
  const page = pageByPath(to.path)
  if (page && !menuVisible(page, session.data_scope?.type)) {
    return { path: '/forbidden', query: { from: to.path } }
  }
  const need = to.meta.caps || []
  if (need.length && !hasAny(need)) {
    return { path: '/forbidden', query: { from: to.path } }
  }
  return true
})

// A page is its own chunk now. If one cannot be fetched (network, or a new
// build replaced the files), say so; reloading the page is up to the user
// because a reload ends the session.
router.onError((err) => {
  const msg = String(err?.message || '')
  if (/dynamically imported module|Importing a module script failed|Loading chunk|Failed to fetch/i.test(msg)) {
    useToast().error('页面资源加载失败，可能是网络问题或系统刚升级。请刷新页面后重试（刷新后需要重新登录）。')
  }
})

window.addEventListener('cp:password-required', () => {
  if (router.currentRoute.value.path !== '/account/password') {
    router.replace('/account/password')
  }
})

// 401 from the server, or another tab ended the shared session: back to the
// login page with the current path as `redirect` and a `reason` to show.
installSessionFlow(router)

installReauthHooks()
createApp(App).use(router).mount('#app')
