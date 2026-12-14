// The route table. It lives apart from main.js so tests can build a router from
// it (ui-registry.test.js checks that every page and every old path still
// resolves). Pages are loaded lazily, one chunk each.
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
const LoginLog = () => import('./pages/LoginLog.vue')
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
const ResourceOverview = () => import('./pages/ResourceOverview.vue')
const Kyc = () => import('./pages/Kyc.vue')
const KycReview = () => import('./pages/KycReview.vue')
const Health = () => import('./pages/Health.vue')
const Trace = () => import('./pages/Trace.vue')
const Alerts = () => import('./pages/Alerts.vue')
const Audit = () => import('./pages/Audit.vue')
const Inbox = () => import('./pages/Inbox.vue')
const NotifySubscriptions = () => import('./pages/NotifySubscriptions.vue')
const NotifyDeliveries = () => import('./pages/NotifyDeliveries.vue')

export const routes = [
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
  { path: '/resource-overview', component: ResourceOverview, meta: { caps: ['provisioning.read'] } },
  { path: '/members', redirect: (to) => ({ path: '/account-center', query: { ...to.query, section: 'accounts' } }) },
  { path: '/account/password', component: PasswordChange },
  { path: '/account/invites', component: Invites, meta: { caps: [], title: '企业邀请' } },
  { path: '/account/email', component: EnterpriseEmail, meta: { caps: [], title: '绑定企业邮箱' } },
  { path: '/account/login-log', component: LoginLog, meta: { caps: [], title: '登录记录' } },
  { path: '/kyc', component: Kyc, meta: { caps: ['kyc.read'] } },
  { path: '/kyc-review', component: KycReview, meta: { caps: ['kyc.read'] } },
  { path: '/health', component: Health, meta: { caps: ['health.read'] } },
  { path: '/traces', component: Trace, meta: { caps: ['trace.read'] } },
  { path: '/alerts', component: Alerts, meta: { caps: ['alert.read'] } },
  { path: '/audit', component: Audit, meta: { caps: ['audit.read'] } },
  { path: '/inbox', component: Inbox, meta: { caps: ['notify.read', 'notify.admin.read'] } },
  { path: '/notify-subscriptions', component: NotifySubscriptions, meta: { caps: ['notify.read', 'notify.write'] } },
  { path: '/notify-deliveries', component: NotifyDeliveries, meta: { caps: ['notify.write', 'notify.admin.read'] } },
]
