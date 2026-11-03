import { createApp } from 'vue'
import { createRouter, createWebHistory } from 'vue-router'
import App from './App.vue'
import Channels from './pages/Channels.vue'
import Routes from './pages/Routes.vue'
import RouteObserve from './pages/RouteObserve.vue'
import Tenants from './pages/Tenants.vue'
import Tokens from './pages/Tokens.vue'
import Blacklist from './pages/Blacklist.vue'
import Playground from './pages/Playground.vue'
import ModelPlaza from './pages/ModelPlaza.vue'
import StudioBench from './pages/StudioBench.vue'
import StudioImage from './pages/StudioImage.vue'
import BatchJobs from './pages/BatchJobs.vue'
import BillingDetails from './pages/BillingDetails.vue'
import CallGuide from './pages/CallGuide.vue'
import Metering from './pages/Metering.vue'
import Pipeline from './pages/Pipeline.vue'
import Login from './pages/Login.vue'
import PasswordChange from './pages/PasswordChange.vue'
import Invites from './pages/Invites.vue'
import EnterpriseEmail from './pages/EnterpriseEmail.vue'
import Home from './pages/Home.vue'
import Forbidden from './pages/Forbidden.vue'
import Users from './pages/Users.vue'
import IdPs from './pages/IdPs.vue'
import Roles from './pages/Roles.vue'
import CapabilityMap from './pages/CapabilityMap.vue'
import RateLimits from './pages/RateLimits.vue'
import AccountCenter from './pages/AccountCenter.vue'
import Validate from './pages/Validate.vue'
import Safety from './pages/Safety.vue'
import Counters from './pages/Counters.vue'
import Holds from './pages/Holds.vue'
import Recharges from './pages/Recharges.vue'
import ReconTickets from './pages/ReconTickets.vue'
import BillingGuide from './pages/BillingGuide.vue'
import ComputePools from './pages/ComputePools.vue'
import ComputeInstances from './pages/ComputeInstances.vue'
import KnowledgeBases from './pages/KnowledgeBases.vue'
import Tools from './pages/Tools.vue'
import Agents from './pages/Agents.vue'
import Catalog from './pages/Catalog.vue'
import Provisioning from './pages/Provisioning.vue'
import Resources from './pages/Resources.vue'
import Kyc from './pages/Kyc.vue'
import KycReview from './pages/KycReview.vue'
import Health from './pages/Health.vue'
import Trace from './pages/Trace.vue'
import Alerts from './pages/Alerts.vue'
import Audit from './pages/Audit.vue'
import Inbox from './pages/Inbox.vue'
import NotifySubscriptions from './pages/NotifySubscriptions.vue'
import NotifyDeliveries from './pages/NotifyDeliveries.vue'
import { api } from './api'
import { session, applyIdentity, clearSession, hasAny, loginPath, setLoginSurface, takeLandCookie, entryMatchesSession } from './auth'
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
    { path: '/prices', redirect: '/home' },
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

let bootPromise = null

async function ensureSession() {
  if (session.loaded) return
  if (!bootPromise) bootPromise = bootSession()
  await bootPromise
}

async function bootSession() {
  const landed = takeLandCookie()
  if (landed) {
    try {
      applyIdentity(await api.me())
    } catch {
      clearSession()
    }
  } else {
    try {
      await api.logout()
    } catch {
      /* drop any cookie the browser still holds */
    }
    clearSession()
  }
  session.loaded = true
}

router.beforeEach(async (to) => {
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
    return { path: loginPath(), query: { redirect: to.fullPath } }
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

window.addEventListener('cp:password-required', () => {
  if (router.currentRoute.value.path !== '/account/password') {
    router.replace('/account/password')
  }
})

window.addEventListener('cp:unauthorized', (ev) => {
  clearSession()
  session.loaded = true
  const dest = loginPath()
  if (router.currentRoute.value.path !== dest) {
    const query = ev.detail === 'ACCOUNT_DISABLED' ? { error: 'account_disabled' } : {}
    router.replace({ path: dest, query })
  }
})

createApp(App).use(router).mount('#app')
