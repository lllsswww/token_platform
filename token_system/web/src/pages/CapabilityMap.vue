<template>
  <section class="card">
    <div v-if="error" class="alert err">{{ error }}</div>
    <div v-if="notice" class="alert ok">{{ notice }}</div>

    <div class="toolbar">
      <label class="grow" style="margin:0;">
        <span class="muted">角色</span>
        <select v-model.number="roleId" @change="loadCodes">
          <option :value="0">请选择</option>
          <option v-for="r in roles" :key="r.id" :value="r.id">{{ r.name }} ({{ r.code }})</option>
        </select>
      </label>
    </div>

    <div v-if="roleId" class="cap-groups">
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

const roles = ref([])
const catalog = ref([])
const selected = ref([])
const roleId = ref(0)
const error = ref('')
const notice = ref('')
const saving = ref(false)

const groups = computed(() => {
  const map = {}
  for (const c of catalog.value) {
    if (!map[c.module]) map[c.module] = []
    map[c.module].push(c)
  }
  return Object.keys(map).sort().map((module) => ({ module, items: map[module] }))
})

async function load() {
  const [rs, caps] = await Promise.all([api.listRoles(), api.listCapabilities()])
  roles.value = rs.items || []
  catalog.value = caps.items || []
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
