import { createApp } from 'vue'
import { createRouter, createWebHistory } from 'vue-router'
import App from './App.vue'
const Channels = () => import('./pages/Channels.vue')
const Routes = () => import('./pages/Routes.vue')
const RouteObserve = () => import('./pages/RouteObserve.vue')
const Tenants = () => import('./pages/Tenants.vue')
const Tokens = () => import('./pages/Tokens.vue')
const Blacklist = () => import('./pages/Blacklist.vue')
const Playground = () => import('./pages/Playground.vue')
const ModelPlaza = () => import('./pages/ModelPlaza.vue')
const StudioBench = () => import('./pages/StudioBench.vue')
const StudioImage = () => import('./pages/StudioImage.vue')
const BatchJobs = () => import('./pages/BatchJobs.vue')
const BillingDetails = () => import('./pages/BillingDetails.vue')
const CallGuide = () => import('./pages/CallGuide.vue')
const Metering = () => import('./pages/Metering.vue')
const Pipeline = () => import('./pages/Pipeline.vue')
const Login = () => import('./pages/Login.vue')
const PasswordChange = () => import('./pages/PasswordChange.vue')
const Invites = () => import('./pages/Invites.vue')
const EnterpriseEmail = () => import('./pages/EnterpriseEmail.vue')
const Home = () => import('./pages/Home.vue')
const Forbidden = () => import('./pages/Forbidden.vue')
const Users = () => import('./pages/Users.vue')
const IdPs = () => import('./pages/IdPs.vue')
const Roles = () => import('./pages/Roles.vue')
const CapabilityMap = () => import('./pages/CapabilityMap.vue')
const RateLimits = () => import('./pages/RateLimits.vue')
const AccountCenter = () => import('./pages/AccountCenter.vue')
const Validate = () => import('./pages/Validate.vue')
const Safety = () => import('./pages/Safety.vue')
const Counters = () => import('./pages/Counters.vue')
const Holds = () => import('./pages/Holds.vue')
const Recharges = () => import('./pages/Recharges.vue')
const ReconTickets = () => import('./pages/ReconTickets.vue')
const BillingGuide = () => import('./pages/BillingGuide.vue')
const ComputePools = () => import('./pages/ComputePools.vue')
const ComputeInstances = () => import('./pages/ComputeInstances.vue')
const Inventory = () => import('./pages/Inventory.vue')
const KnowledgeBases = () => import('./pages/KnowledgeBases.vue')
const Tools = () => import('./pages/Tools.vue')
const Agents = () => import('./pages/Agents.vue')
const Catalog = () => import('./pages/Catalog.vue')
const Provisioning = () => import('./pages/Provisioning.vue')
const Prices = () => import('./pages/Prices.vue')
const Resources = () => import('./pages/Resources.vue')
const Kyc = () => import('./pages/Kyc.vue')
const KycReview = () => import('./pages/KycReview.vue')
const Health = () => import('./pages/Health.vue')
const Trace = () => import('./pages/Trace.vue')
const Alerts = () => import('./pages/Alerts.vue')
const Audit = () => import('./pages/Audit.vue')
const Inbox = () => import('./pages/Inbox.vue')
const NotifySubscriptions = () => import('./pages/NotifySubscriptions.vue')
const NotifyDeliveries = () => import('./pages/NotifyDeliveries.vue')
import { api, abortRouteRequests } from './api'
import { useToast } from './composables/useToast'
import { session, clearSession, hasAny, setLoginSurface, entryMatchesSession } from './auth'
import { ensureSession } from './boot'
import { guardLoginRedirect, installSessionFlow } from './session-flow'
import { installReauthHooks } from './composables/useReauth'
import { firstAllowedPath, menuVisible, pageByPath } from './ui-registry'
import './styles.css'

const router = createRouter({
  history: createWebHistory(),
  routes: [
    { path: '/login', component: Login, meta: { public: true, login: 'console' } },
    { path: '/portal/login', component: Login, meta: { public: true, login: 'portal' } },
    { path: '/', redirect: '/home' },
    { path: '/home', component: Home, meta: { caps: [] } },
    { path: '/forbidden', component: Forbidden, meta: { caps: [] } },
    { path: '/channels', component: Channels, meta: { caps: ['channel.read'] } },
    { path: '/routes', component: Routes, meta: { caps: ['route.read'] } },
    { path: '/routing', component: RouteObserve, meta: { caps: ['channel.health.read'] } },
    { path: '/tenants', component: Tenants, meta: { caps: ['tenant.read'] } },
    { path: '/tokens', component: Tokens, meta: { caps: ['token.read'] } },
    { path: '/token-blacklist', component: Blacklist, meta: { caps: ['token.read'] } },
    { path: '/models', component: ModelPlaza, meta: { caps: ['route.read', 'sku.read'] } },
    { path: '/batch', component: BatchJobs, meta: { caps: ['playground.execute'] } },
    { path: '/studio/chat', component: StudioBench, meta: { caps: ['playground.execute'], studio: 'chat' } },
    { path: '/studio/image', component: StudioImage, meta: { caps: ['playground.execute'] } },
    { path: '/studio/video', component: StudioBench, meta: { caps: ['playground.execute'], studio: 'video' } },
    { path: '/studio/speech', component: StudioBench, meta: { caps: ['playground.execute'], studio: 'speech' } },
    { path: '/billing-details', component: BillingDetails, meta: { caps: ['usage.read', 'invoice.read', 'order.read'] } },
    { path: '/playground', component: Playground, meta: { caps: ['playground.execute'] } },
    { path: '/api-guide', component: CallGuide, meta: { caps: ['token.read', 'playground.execute'] } },
    { path: '/usage', redirect: (to) => ({ path: '/account-center', query: { ...to.query, section: 'usage' } }) },
    { path: '/metering', component: Metering, meta: { caps: ['metering.read'] } },
    { path: '/pipeline', component: Pipeline, meta: { caps: ['metering.read'] } },
    { path: '/users', component: Users, meta: { caps: ['iam.read'] } },
    { path: '/idps', component: IdPs, meta: { caps: ['iam.idp.read'] } },
    { path: '/roles', component: Roles, meta: { caps: ['iam.read'] } },
    { path: '/capabilities', component: CapabilityMap, meta: { caps: ['iam.write'] } },
    { path: '/rate-limits', component: RateLimits, meta: { caps: ['ratelimit.read'] } },
    { path: '/account-center', component: AccountCenter, meta: { caps: ['member.read', 'quota.read', 'budget.read'] } },
    { path: '/quotas', redirect: (to) => ({ path: '/account-center', query: { ...to.query, section: 'quotas' } }) },
    { path: '/budgets', redirect: (to) => ({ path: '/account-center', query: { ...to.query, section: 'budgets' } }) },
    { path: '/validate', component: Validate, meta: { caps: ['validate.read'] } },
    { path: '/safety', component: Safety, meta: { caps: ['safety.read'] } },
    { path: '/counters', component: Counters, meta: { caps: ['ratelimit.read', 'quota.read'] } },
    { path: '/accounts', redirect: '/recharges' },
    { path: '/ledger', redirect: (to) => ({ path: '/billing-details', query: { ...to.query, section: 'ledger' } }) },
    { path: '/holds', component: Holds, meta: { caps: ['hold.read'] } },
    { path: '/credits', redirect: '/recharges' },
    { path: '/prices', component: Prices, meta: { caps: ['price.read'] } },
    { path: '/recharges', component: Recharges, meta: { caps: ['recharge.read'] } },
    { path: '/payments', redirect: '/orders' },
    { path: '/cashier/order/:orderNo', redirect: '/orders' },
    { path: '/cashier/:paymentNo', redirect: '/orders' },
    { path: '/orders', redirect: (to) => ({ path: '/billing-details', query: { ...to.query, section: 'orders' } }) },
    { path: '/bills', redirect: (to) => ({ path: '/billing-details', query: { ...to.query, section: 'bills' } }) },
    { path: '/invoices', redirect: (to) => ({ path: '/billing-details', query: { ...to.query, section: 'invoices' } }) },
    { path: '/recon-tickets', component: ReconTickets, meta: { caps: ['bill.read'] } },
    { path: '/billing-guide', component: BillingGuide, meta: { caps: ['bill.read'] } },
    { path: '/compute/pools', component: ComputePools, meta: { caps: ['compute.pool.read'] } },
    { path: '/compute/inventory', component: Inventory, meta: { caps: ['compute.pool.read'] } },
    { path: '/compute/instances', component: ComputeInstances, meta: { caps: ['compute.instance.read'] } },
    { path: '/knowledge-bases', component: KnowledgeBases, meta: { caps: ['kb.read'] } },
    { path: '/tools', component: Tools, meta: { caps: ['tool.read'] } },
    { path: '/agents', component: Agents, meta: { caps: ['agent.read'] } },
    { path: '/catalog', component: Catalog, meta: { caps: ['sku.read'] } },
    { path: '/bundles', redirect: (to) => ({ path: '/catalog', query: { ...to.query, view: to.query.view || 'bundle' } }) },
    { path: '/provisioning', component: Provisioning, meta: { caps: ['provisioning.read'] } },
    { path: '/resources', component: Resources, meta: { caps: ['provisioning.read'] } },
    { path: '/members', redirect: (to) => ({ path: '/account-center', query: { ...to.query, section: 'accounts' } }) },
    { path: '/account/password', component: PasswordChange },
    { path: '/account/invites', component: Invites, meta: { caps: [] } },
    { path: '/account/email', component: EnterpriseEmail, meta: { caps: [] } },
    { path: '/kyc', component: Kyc, meta: { caps: ['kyc.read'] } },
    { path: '/kyc-review', component: KycReview, meta: { caps: ['kyc.read'] } },
    { path: '/health', component: Health, meta: { caps: ['health.read'] } },
    { path: '/traces', component: Trace, meta: { caps: ['trace.read'] } },
    { path: '/alerts', component: Alerts, meta: { caps: ['alert.read'] } },
    { path: '/audit', component: Audit, meta: { caps: ['audit.read'] } },
    { path: '/inbox', component: Inbox, meta: { caps: ['notify.read', 'notify.admin.read'] } },
    { path: '/notify-subscriptions', component: NotifySubscriptions, meta: { caps: ['notify.read', 'notify.write'] } },
    { path: '/notify-deliveries', component: NotifyDeliveries, meta: { caps: ['notify.write', 'notify.admin.read'] } },
  ],
})

router.beforeEach(async (to, from) => {
  // Leaving a page: drop the GETs it still has in flight (a query-only change
  // such as ?section= stays on the same page and keeps them).
  if (from.path !== to.path) abortRouteRequests()
  await ensureSession()
  if (to.meta.login) setLoginSurface(to.meta.login)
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
