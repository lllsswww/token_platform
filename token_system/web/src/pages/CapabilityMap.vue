<template>
  <section class="card">
    <p class="lead tight">四个预置角色按「平台 / 租户」和「能改 / 只能看」切开。选中后勾选能力码；菜单只认勾上的码，不认角色中文名。</p>
    <div v-if="error" class="alert err">{{ error }}</div>
    <div v-if="notice" class="alert ok">{{ notice }}</div>

    <div class="role-pick">
      <button
        v-for="r in roles"
        :key="r.id"
        class="role-pick-card"
        :class="{ selected: roleId === r.id }"
        type="button"
        @click="pickRole(r.id)"
      >
        <div class="role-pick-head">
          <strong>{{ r.name }}</strong>
          <span class="badge" :class="scopeTone(r.code)">{{ hintFor(r.code).scope }}</span>
        </div>
        <div class="muted tiny">{{ hintFor(r.code).audience }} · <span class="mono">{{ r.code }}</span></div>
        <p>{{ hintFor(r.code).summary }}</p>
      </button>
    </div>

    <div v-if="roleId" class="cap-groups">
      <p class="muted tiny">当前：{{ currentRole?.name }}。改完后，该角色下的账号重新登录（或刷新）菜单才会变。</p>
      <div v-for="group in groups" :key="group.module" class="cap-group">
        <h2>{{ group.module }}</h2>
        <label v-for="c in group.items" :key="c.code" class="check">
          <input v-model="selected" type="checkbox" :value="c.code" />
          <span>{{ c.name }}</span>
          <span class="mono muted">{{ c.code }}</span>
        </label>
      </div>
      <div class="actions">
        <button class="btn" type="button" :disabled="saving" @click="save">保存映射</button>
      </div>
    </div>
  </section>
</template>

<script setup>
import { computed, onMounted, ref } from 'vue'
import { api } from '../api'
import { applyIdentity } from '../auth'
import { hintFor, isPlatformPreset } from '../role-hints'

const roles = ref([])
const catalog = ref([])
const selected = ref([])
const roleId = ref(0)
const error = ref('')
const notice = ref('')
const saving = ref(false)

const currentRole = computed(() => roles.value.find((r) => r.id === roleId.value) || null)

const groups = computed(() => {
  const map = {}
  for (const c of catalog.value) {
    if (!map[c.module]) map[c.module] = []
    map[c.module].push(c)
  }
  return Object.keys(map).sort().map((module) => ({ module, items: map[module] }))
})

function scopeTone(code) {
  if (isPlatformPreset(code)) return 'tone-available'
  if (code === 'tenant_admin') return 'warn'
  return 'off'
}

async function load() {
  const [rs, caps] = await Promise.all([api.listRoles(), api.listCapabilities()])
  roles.value = rs.items || []
  catalog.value = caps.items || []
}

async function pickRole(id) {
  roleId.value = id
  await loadCodes()
}

async function loadCodes() {
  notice.value = ''
  error.value = ''
  if (!roleId.value) {
    selected.value = []
    return
  }
  const data = await api.getRoleCapabilities(roleId.value)
  selected.value = data.codes || []
}

async function save() {
  saving.value = true
  error.value = ''
  notice.value = ''
  try {
    await api.putRoleCapabilities(roleId.value, selected.value)
    notice.value = '已保存。相关账号重新登录（或刷新）后菜单立即按新清单变化。'
    try {
      const me = await api.me()
      applyIdentity(me)
    } catch { /* ignore */ }
  } catch (e) {
    error.value = e.message
  } finally {
    saving.value = false
  }
}

onMounted(async () => {
  try { await load() } catch (e) { error.value = e.message }
})
</script>
