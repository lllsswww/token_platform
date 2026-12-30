<template>
  <div class="app-root" :class="{ 'is-auth': isPublic, 'is-app': !isPublic }">
    <div v-if="ambientOn" ref="ambientEl" class="ambient" aria-hidden="true" data-ambient>
      <div class="layer layer-a"><span class="orb orb-a"></span></div>
      <div class="layer layer-b"><span class="orb orb-b"></span></div>
      <div class="layer layer-c"><span class="orb orb-c"></span></div>
      <div class="layer layer-spot"><span class="orb orb-spot"></span></div>
      <div class="layer layer-mesh"><span class="mesh"></span></div>
      <span class="sheen"></span>
    </div>
  <!-- Before the first navigation settles there is no route yet. Drawing the console shell then
       flashed an empty menu and a logout button on every refresh of a login page. -->
  <div v-if="booting" class="auth-shell" aria-busy="true"></div>
  <div v-else-if="isPublic || mustChangePassword" class="auth-shell">
    <router-view />
  </div>
  <div v-else-if="portal" class="shell portal-shell">
    <a class="skip-link" href="#main">跳到内容</a>
    <aside class="sidebar">
      <router-link to="/home" class="brand-block" title="回到概览">
        <div class="brand-mark" aria-hidden="true">T</div>
        <div>
          <div class="brand">Token 运营</div>
          <div class="brand-sub">客户门户</div>
        </div>
      </router-link>
      <nav class="nav" aria-label="主导航">
        <router-link to="/home">概览</router-link>
        <div v-for="g in portalGroups" :key="g.name" class="portal-side-group">
          <div class="nav-label">{{ g.name }}</div>
          <router-link v-for="item in g.items" :key="item.path" :to="item.path">
            {{ item.portalName || item.name }}
            <span v-if="item.path === '/inbox' && unread > 0" class="nav-count">{{ unreadLabel }}</span>
            <span v-if="item.path === '/kyc' && kycPersonalPending" class="nav-dot" data-kyc-dot aria-label="个人实名未完成"></span>
          </router-link>
        </div>
      </nav>
      <div class="side-foot">
        <router-link v-if="hasCap('token.read') || hasCap('playground.execute')" to="/api-guide">文档中心</router-link>
        <label class="side-setting">
          <span>界面动效</span>
          <select :value="motionPref" aria-label="界面动效" :title="motionHint" data-motion-select @change="setMotion($event.target.value)">
            <option v-for="p in MOTION_PREFS" :key="p" :value="p">{{ MOTION_LABELS[p] }}</option>
          </select>
        </label>
      </div>
    </aside>
    <div class="portal-main">
      <header class="portal-top">
        <h1 class="portal-title">{{ pageTitle }}</h1>
        <button type="button" class="nav-search nav-search-top" data-nav-search aria-label="搜索页面" @click="openSearch">
          <span>搜索</span><kbd aria-hidden="true">{{ shortcutLabel }}</kbd>
        </button>
        <div class="who" @mouseenter="menuOpen = true" @mouseleave="menuOpen = false" @focusout="onMenuFocusOut">
          <button
            type="button"
            class="who-btn"
            :aria-expanded="menuOpen"
            aria-haspopup="menu"
            @click="menuOpen = !menuOpen"
            @keydown.esc="menuOpen = false"
          >
            <span class="avatar">{{ initial }}</span>
            <span class="who-text">
              <span class="who-name">{{ shownName }}</span>
              <span v-if="roleText" class="who-role">{{ roleText }}</span>
            </span>
          </button>
          <div v-if="menuOpen" class="who-menu" role="menu">
            <div class="who-id">
              <strong>{{ shownName }}</strong>
              <span v-if="roleText" class="who-role">{{ roleText }}</span>
              <span v-if="portal" class="muted tiny">{{ scopeText }}</span>
              <span class="muted tiny">{{ session.user?.phone || session.user?.email || '未填写联系方式' }}</span>
            </div>
            <router-link v-if="portal && hasCap('recharge.read')" to="/recharges" role="menuitem" @click="menuOpen = false">余额充值</router-link>
            <router-link v-if="hasCap('order.read')" to="/billing-details?section=orders" role="menuitem" @click="menuOpen = false">订单</router-link>
            <router-link v-if="hasCap('token.read')" to="/tokens" role="menuitem" @click="menuOpen = false">API Key</router-link>
            <router-link to="/account/email" role="menuitem" @click="menuOpen = false">绑定企业邮箱</router-link>
            <router-link to="/account/login-log" role="menuitem" @click="menuOpen = false">登录记录</router-link>
            <router-link v-if="hasCap('notify.read')" to="/inbox" role="menuitem" @click="menuOpen = false">通知<span v-if="unread > 0" class="nav-count">{{ unreadLabel }}</span></router-link>
            <button type="button" role="menuitem" @click="onLogout">退出</button>
          </div>
        </div>
      </header>
      <main id="main" class="workspace">
        <router-view :key="route.path" />
      </main>
    </div>
    <router-link v-if="hasCap('notify.read')" class="help-bubble" to="/inbox" title="站内信">信</router-link>
  </div>
  <div v-else class="shell">
    <a class="skip-link" href="#main">跳到内容</a>
    <aside class="sidebar">
      <router-link to="/home" class="brand-block" title="回到仪表盘">
        <div class="brand-mark" aria-hidden="true">T</div>
        <div>
          <div class="brand">Token 运营</div>
          <div class="brand-sub">管理控制台</div>
        </div>
      </router-link>
      <button type="button" class="nav-search" data-nav-search @click="openSearch">
        <span>搜索页面、租户、商品</span><kbd aria-hidden="true">{{ shortcutLabel }}</kbd>
      </button>
      <nav class="nav" aria-label="主导航">
        <div class="nav-home-group">
          <router-link to="/home">仪表盘</router-link>
        </div>
        <div
          v-for="g in menuGroups"
          :key="g.name"
          class="nav-group"
          :class="{ open: nav.isOpen(g.name), 'has-current': g.name === currentGroup }"
          :data-nav-group="g.name"
        >
          <button
            class="nav-group-toggle"
            type="button"
            :aria-expanded="nav.isOpen(g.name)"
            :aria-controls="'nav-' + g.name"
            @click="nav.toggle(g.name)"
          >
            <span>{{ g.name }}</span>
            <span class="nav-chevron" aria-hidden="true"></span>
          </button>
          <div :id="'nav-' + g.name" class="nav-group-panel" :inert="!nav.isOpen(g.name)">
            <div class="nav-group-items">
              <router-link v-for="item in g.items" :key="item.path" :to="item.path">{{ item.name }}</router-link>
            </div>
          </div>
        </div>
      </nav>
      <label class="side-setting">
        <span>界面动效</span>
        <select :value="motionPref" aria-label="界面动效" :title="motionHint" data-motion-select @change="setMotion($event.target.value)">
          <option v-for="p in MOTION_PREFS" :key="p" :value="p">{{ MOTION_LABELS[p] }}</option>
        </select>
      </label>
      <div class="userchip">
        <span class="avatar">{{ initial }}</span>
        <span class="userchip-meta">
          <strong>{{ session.user?.name }}</strong>
          <span class="muted">{{ scopeText }}</span>
        </span>
        <button class="btn secondary btn-sm" type="button" @click="onLogout">退出</button>
      </div>
    </aside>
    <main id="main" class="workspace">
      <div v-if="currentPage && currentPage.path !== '/home' && currentPage.path !== '/forbidden'" class="page-head">
        <nav class="crumb" aria-label="面包屑">
          <router-link to="/home">仪表盘</router-link>
          <template v-if="currentPage.group">
            <span class="crumb-sep" aria-hidden="true">/</span>
            <span class="crumb-group" data-crumb-group>{{ currentPage.group }}</span>
          </template>
          <span class="crumb-sep" aria-hidden="true">/</span>
          <span aria-current="page">{{ currentPage.name }}</span>
        </nav>
        <h1>{{ currentPage.name }}</h1>
      </div>
      <router-view />
    </main>
  </div>
  <Toast />
  <ConfirmDialog />
  <PromptDialog />
  <ReauthDialog />
  <IdleDialog />
  <GlobalSearch v-if="!isPublic && !mustChangePassword && session.user" />
  </div>
</template>

<script setup>
import { computed, onMounted, onUnmounted, ref, watch } from 'vue'
import { START_LOCATION, useRoute, useRouter } from 'vue-router'
import { api } from './api'
import { session, hasAny, hasCap, clearSession, accountName, scopeLabel, loginPath } from './auth'
import { sessionRoleLabel } from './role-hints'
import { registry, pageByPath, menuVisible } from './ui-registry'
import { buildGroups, createNavState } from './nav-groups'
import { createAmbient } from './ambient'
import { MOTION_LABELS, MOTION_PREFS, ambientWanted } from './motion-pref'
import { useMotion } from './composables/useMotion'
import { installSearchShortcut, openSearch } from './composables/useGlobalSearch'
import GlobalSearch from './components/GlobalSearch.vue'
import Toast from './components/Toast.vue'
import ConfirmDialog from './components/ConfirmDialog.vue'
import PromptDialog from './components/PromptDialog.vue'
import ReauthDialog from './components/ReauthDialog.vue'
import IdleDialog from './components/IdleDialog.vue'
import { usePolling } from './composables/usePolling'
import { startIdleWatch, stopIdleWatch } from './composables/useIdleSession'
import { expireIdleSession } from './session-flow'

const route = useRoute()
const router = useRouter()
const ambientEl = ref(null)
const menuOpen = ref(false)
const unread = ref(0)
const unreadLabel = computed(() => (unread.value > 99 ? '99+' : String(unread.value)))
const kycPersonalPending = ref(false)

async function refreshKycDot() {
  const kyc = await api.getKYC()
  if (!portal.value || !hasCap('kyc.write')) return
  kycPersonalPending.value = (kyc?.personal_status || 'none') !== 'verified'
}

const kycPoll = usePolling(refreshKycDot, { interval: 60000, immediate: true, autoStart: false })

function startKycDot() {
  kycPoll.stop()
  kycPoll.start()
}

function stopKycDot() {
  kycPoll.stop()
  kycPersonalPending.value = false
}

function onUnreadEvent(ev) {
  const n = Number(ev.detail)
  if (Number.isFinite(n) && n >= 0) unread.value = n
}

// A failed pull leaves the badge at the last known count; the poller sees the
// failure and backs off (60 s -> 60 s cap), and pauses while the tab is hidden.
const unreadPoll = usePolling(async () => {
  if (!portal.value || !hasCap('notify.read')) return
  const data = await api.listNotifications('unread=1')
  unread.value = data.unread || 0
}, { interval: 60000, immediate: true, autoStart: false })

function startUnread() {
  stopUnread()
  if (!portal.value || !hasCap('notify.read')) {
    unread.value = 0
    return
  }
  unreadPoll.start()
}

function stopUnread() {
  unreadPoll.stop()
}

const booting = ref(router.currentRoute.value === START_LOCATION)
if (booting.value) router.isReady().then(() => { booting.value = false }, () => { booting.value = false })
const isPublic = computed(() => !!route.meta.public)
const mustChangePassword = computed(() => session.mustChangePassword)
const portal = computed(() => session.data_scope?.type === 'tenant')
const menuItems = computed(() => registry.filter((p) => p.menu && hasAny(p.caps) && menuVisible(p, session.data_scope?.type)))
const portalGroups = computed(() => buildGroups(menuItems.value, { portal: true, strict: true }))
const pageTitle = computed(() => {
  if (route.path === '/home') return '概览'
  const page = currentPage.value
  // account pages are not in the page registry; their route carries the title
  return page?.portalName || page?.name || route.meta?.title || ''
})
const menuGroups = computed(() => buildGroups(menuItems.value))
const currentPage = computed(() => pageByPath(route.path))
const currentGroup = computed(() => currentPage.value?.group || '')
const shownName = computed(() => (portal.value ? accountName() : (session.user?.name || '')))
const initial = computed(() => (shownName.value || session.user?.name || '?').slice(0, 1).toUpperCase())
const scopeText = computed(() => scopeLabel())
const roleText = computed(() => sessionRoleLabel(session.roles))

// ---- ambient background (batch 4C) -----------------------------------------------
// Off in the console, on for the login pages and the customer portal's home,
// and the user can change that ("界面动效"). While it is on it only draws frames
// while the pointer moves (ambient.js). The OS "reduce motion" setting wins.
const { pref: motionPref, set: setMotion } = useMotion()
const motionHint = '默认：登录页和客户门户首页开启，管理控制台关闭。系统开启「减少动态效果」时一律关闭。'
const reducedMotion = ref(false)
let reducedQuery = null
function onReducedChange(ev) {
  reducedMotion.value = !!ev.matches
}
let ambient = null

const ambientOn = computed(() => ambientWanted({
  pref: motionPref.value,
  reduced: reducedMotion.value,
  authPage: isPublic.value || mustChangePassword.value,
  portalHome: portal.value && route.path === '/home',
}))

watch([ambientOn, ambientEl], ([on, el]) => {
  ambient?.stop()
  ambient = null
  if (on && el) {
    ambient = createAmbient({ el })
    ambient.start()
  }
}, { flush: 'post' })

const shortcutLabel = /Mac|iPhone|iPad/i.test(globalThis.navigator?.platform || '') ? '⌘K' : 'Ctrl K'
let removeShortcut = null

onMounted(() => {
  window.addEventListener('cp:unread', onUnreadEvent)
  startUnread()
  if (typeof window.matchMedia === 'function') {
    reducedQuery = window.matchMedia('(prefers-reduced-motion: reduce)')
    reducedMotion.value = reducedQuery.matches
    reducedQuery.addEventListener?.('change', onReducedChange)
  }
  removeShortcut = installSearchShortcut(() => !isPublic.value && !mustChangePassword.value && !!session.user)
})

onUnmounted(() => {
  stopUnread()
  window.removeEventListener('cp:unread', onUnreadEvent)
  reducedQuery?.removeEventListener?.('change', onReducedChange)
  removeShortcut?.()
  ambient?.stop()
  ambient = null
})

// ---- sidebar groups (batch 4C) ----------------------------------------------------
// The page you are on opens its own group, on every navigation and on the
// first one after sign-in (a refresh signs out; coming back lands on the page
// with its group already open). Groups opened or closed by hand are remembered
// per account for this tab and forgotten on sign-out.
const nav = createNavState()

watch(
  () => session.user?.name || '',
  (name) => nav.setOwner(name),
  { immediate: true },
)

watch(
  [() => route.path, () => session.user?.name || ''],
  () => {
    if (isPublic.value || portal.value || !session.user) return
    nav.reveal(currentGroup.value)
  },
  { immediate: true, flush: 'post' },
)

watch(portal, () => {
  startUnread()
})

watch(
  () => portal.value && hasCap('kyc.write'),
  (on) => {
    if (on) startKycDot()
    else stopKycDot()
  },
  { immediate: true },
)

watch(
  () => route.path,
  () => {
    if (portal.value && hasCap('kyc.write')) kycPoll.trigger()
  },
)

// Idle timeout (VITE_IDLE_TIMEOUT_MIN, off by default): only while someone is
// signed in and looking at an app page.
watch(
  () => !!session.user && !isPublic.value,
  (active) => {
    if (active) startIdleWatch({ router, onTimeout: () => expireIdleSession(router) })
    else stopIdleWatch()
  },
  { immediate: true },
)
onUnmounted(stopIdleWatch)

function onMenuFocusOut(ev) {
  if (!ev.currentTarget.contains(ev.relatedTarget)) menuOpen.value = false
}

async function onLogout() {
  let dest = loginPath()
  try {
    const data = await api.logout()
    if (data?.idp_logout_url) dest = data.idp_logout_url
  } catch {
    /* still leave */
  }
  nav.reset()
  clearSession()
  session.loaded = true
  if (/^https?:\/\//.test(dest)) {
    window.location.href = dest
    return
  }
  router.replace(dest)
}
</script>
