<template>
  <div class="app-root" :class="{ 'is-auth': isPublic, 'is-app': !isPublic }">
    <div ref="ambientEl" class="ambient" aria-hidden="true">
      <div class="layer layer-a"><span class="orb orb-a"></span></div>
      <div class="layer layer-b"><span class="orb orb-b"></span></div>
      <div class="layer layer-c"><span class="orb orb-c"></span></div>
      <div class="layer layer-spot"><span class="orb orb-spot"></span></div>
      <div class="layer layer-mesh"><span class="mesh"></span></div>
      <span class="sheen"></span>
    </div>
  <div v-if="isPublic || mustChangePassword" class="auth-shell">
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
          </router-link>
        </div>
      </nav>
      <div class="side-foot">
        <router-link v-if="hasCap('token.read') || hasCap('playground.execute')" to="/api-guide">文档中心</router-link>
      </div>
    </aside>
    <div class="portal-main">
      <header class="portal-top">
        <h1 class="portal-title">{{ pageTitle }}</h1>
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
              <span class="who-name">{{ session.user?.name }}</span>
              <span v-if="roleText" class="who-role">{{ roleText }}</span>
            </span>
          </button>
          <div v-if="menuOpen" class="who-menu" role="menu">
            <div class="who-id">
              <strong>{{ session.user?.name }}</strong>
              <span v-if="roleText" class="who-role">{{ roleText }}</span>
              <span class="muted tiny">{{ session.user?.phone || session.user?.email || '未填写联系方式' }}</span>
            </div>
            <router-link v-if="hasCap('recharge.read')" to="/recharges" role="menuitem" @click="menuOpen = false">余额充值</router-link>
            <router-link v-if="hasCap('order.read')" to="/billing-details?section=orders" role="menuitem" @click="menuOpen = false">订单</router-link>
            <router-link v-if="hasCap('token.read')" to="/tokens" role="menuitem" @click="menuOpen = false">API Key</router-link>
            <router-link to="/account/email" role="menuitem" @click="menuOpen = false">绑定企业邮箱</router-link>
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
      <nav class="nav" aria-label="主导航">
        <div class="nav-home-group">
          <router-link to="/home">仪表盘</router-link>
        </div>
        <div
          v-for="g in menuGroups"
          :key="g.name"
          class="nav-group"
          :class="{ open: isGroupOpen(g.name) }"
        >
          <button
            class="nav-group-toggle"
            type="button"
            :aria-expanded="isGroupOpen(g.name)"
            :aria-controls="'nav-' + g.name"
            @click="toggleGroup(g.name)"
          >
            <span>{{ g.name }}</span>
            <span class="nav-chevron" aria-hidden="true"></span>
          </button>
          <div :id="'nav-' + g.name" class="nav-group-panel" :inert="!isGroupOpen(g.name)">
            <div class="nav-group-items">
              <router-link v-for="item in g.items" :key="item.path" :to="item.path">{{ item.name }}</router-link>
            </div>
          </div>
        </div>
      </nav>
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
          <span class="crumb-sep" aria-hidden="true">/</span>
          <span>{{ currentPage.name }}</span>
        </nav>
        <h1>{{ currentPage.name }}</h1>
        <p v-if="currentPage.blurb" class="lead">{{ currentPage.blurb }}</p>
      </div>
      <router-view />
    </main>
  </div>
  <Toast />
  <ConfirmDialog />
  <PromptDialog />
  <ReauthDialog />
  <IdleDialog />
  </div>
</template>

<script setup>
import { computed, onMounted, onUnmounted, reactive, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { api } from './api'
import { session, hasAny, hasCap, clearSession, scopeLabel, loginPath } from './auth'
import { sessionRoleLabel } from './role-hints'
import { registry, pageByPath, menuVisible } from './ui-registry'
import Toast from './components/Toast.vue'
import ConfirmDialog from './components/ConfirmDialog.vue'
import PromptDialog from './components/PromptDialog.vue'
import ReauthDialog from './components/ReauthDialog.vue'
import IdleDialog from './components/IdleDialog.vue'
import { usePolling } from './composables/usePolling'
import { startIdleWatch, stopIdleWatch } from './composables/useIdleSession'
import { expireIdleSession } from './session-flow'

const NAV_OPEN_KEY = 'nav-open-groups'
const route = useRoute()
const router = useRouter()
const openGroups = reactive({})
const ambientEl = ref(null)
const menuOpen = ref(false)
const unread = ref(0)
const unreadLabel = computed(() => (unread.value > 99 ? '99+' : String(unread.value)))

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

const pointer = {
  tx: 0.5,
  ty: 0.38,
  x: 0.5,
  y: 0.38,
  lastX: 0.5,
  lastY: 0.38,
  raf: 0,
}

function prefersReducedMotion() {
  return window.matchMedia('(prefers-reduced-motion: reduce)').matches
}

function setAmbientVars() {
  const el = ambientEl.value
  if (!el) return
  const px = (pointer.x - 0.5) * 2
  const py = (pointer.y - 0.5) * 2
  const vx = (pointer.x - pointer.lastX) * 28
  const vy = (pointer.y - pointer.lastY) * 28
  const speed = Math.min(1, Math.hypot(vx, vy) * 1.4)
  el.style.setProperty('--mx', `${(pointer.x * 100).toFixed(3)}%`)
  el.style.setProperty('--my', `${(pointer.y * 100).toFixed(3)}%`)
  el.style.setProperty('--px', px.toFixed(4))
  el.style.setProperty('--py', py.toFixed(4))
  el.style.setProperty('--speed', speed.toFixed(4))
}

function tickAmbient() {
  pointer.x += (pointer.tx - pointer.x) * 0.28
  pointer.y += (pointer.ty - pointer.y) * 0.28
  setAmbientVars()
  pointer.lastX = pointer.x
  pointer.lastY = pointer.y
  pointer.raf = requestAnimationFrame(tickAmbient)
}

function onPointerMove(ev) {
  if (ev.pointerType === 'touch') return
  pointer.tx = ev.clientX / Math.max(1, window.innerWidth)
  pointer.ty = ev.clientY / Math.max(1, window.innerHeight)
  ambientEl.value?.classList.add('is-live')
}

function onPointerLeave() {
  pointer.tx = 0.5
  pointer.ty = 0.38
  ambientEl.value?.classList.remove('is-live')
}

onMounted(() => {
  window.addEventListener('cp:unread', onUnreadEvent)
  startUnread()
  if (prefersReducedMotion()) return
  window.addEventListener('pointermove', onPointerMove, { passive: true })
  document.documentElement.addEventListener('mouseleave', onPointerLeave)
  pointer.raf = requestAnimationFrame(tickAmbient)
})

onUnmounted(() => {
  stopUnread()
  window.removeEventListener('cp:unread', onUnreadEvent)
  window.removeEventListener('pointermove', onPointerMove)
  document.documentElement.removeEventListener('mouseleave', onPointerLeave)
  if (pointer.raf) cancelAnimationFrame(pointer.raf)
})

const isPublic = computed(() => !!route.meta.public)
const mustChangePassword = computed(() => session.mustChangePassword)
const portal = computed(() => session.data_scope?.type === 'tenant')
const menuItems = computed(() => registry.filter((p) => p.menu && hasAny(p.caps) && menuVisible(p, session.data_scope?.type)))
const portalGroups = computed(() => {
  const order = ['探索', '体验中心', '账户管理', '选购', '费用', '资源', '通知']
  return order
    .map((name) => ({ name, items: menuItems.value.filter((item) => item.portalGroup === name) }))
    .filter((g) => g.items.length)
})
const pageTitle = computed(() => {
  if (route.path === '/home') return '概览'
  const page = currentPage.value
  return page?.portalName || page?.name || ''
})
const menuGroups = computed(() => {
  const groups = []
  for (const item of menuItems.value) {
    const name = item.group || '其它'
    let g = groups.find((x) => x.name === name)
    if (!g) {
      g = { name, items: [] }
      groups.push(g)
    }
    g.items.push(item)
  }
  return groups
})
const currentPage = computed(() => pageByPath(route.path))
const initial = computed(() => (session.user?.name || '?').slice(0, 1).toUpperCase())
const scopeText = computed(() => scopeLabel())
const roleText = computed(() => sessionRoleLabel(session.roles))

function resetOpenGroups() {
  for (const name of Object.keys(openGroups)) {
    delete openGroups[name]
  }
  try {
    sessionStorage.removeItem(NAV_OPEN_KEY)
  } catch {
    /* ignore */
  }
}

resetOpenGroups()

function isGroupOpen(name) {
  return !!openGroups[name]
}

function toggleGroup(name) {
  openGroups[name] = !openGroups[name]
}

watch(
  () => route.path,
  (path, prev) => {
    if (isPublic.value) return
    if (!prev || prev === '/login') return
    const group = currentPage.value?.group
    if (group) openGroups[group] = true
  },
)

watch(isPublic, (pub) => {
  if (pub) resetOpenGroups()
})

watch(portal, () => {
  startUnread()
})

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

watch(
  () => session.user?.name || '',
  (cur, prev) => {
    if (cur === prev) return
    resetOpenGroups()
  },
)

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
  resetOpenGroups()
  clearSession()
  session.loaded = true
  if (/^https?:\/\//.test(dest)) {
    window.location.href = dest
    return
  }
  router.replace(dest)
}
</script>
