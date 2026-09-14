<template>
  <section class="card">
    <div v-if="error" class="alert err">{{ error }}</div>
    <div v-if="notice" class="alert ok">{{ notice }}</div>

    <div class="toolbar">
      <button v-if="canCreate" class="btn" type="button" @click="startCreate">新建租户</button>
    </div>

    <form v-if="editing" class="inset-form" @submit.prevent="save">
      <div class="grid2">
        <div>
          <label>名称</label>
          <input v-model="form.name" required placeholder="默认租户" />
        </div>
        <div>
          <label>状态</label>
          <select v-model="form.status">
            <option value="active">启用</option>
            <option value="disabled">停用</option>
          </select>
        </div>
        <div>
          <label>账期</label>
          <select v-model="form.billing_cycle">
            <option value="monthly">按月</option>
          </select>
        </div>
        <div>
          <label>结算币种</label>
          <input v-model="form.settlement_currency" maxlength="8" placeholder="CNY" />
        </div>
      </div>
      <div class="actions" style="margin-top: 14px;">
        <button class="btn secondary" type="button" @click="editing = false">取消</button>
        <button class="btn" type="submit" :disabled="saving">保存</button>
      </div>
    </form>

    <table>
      <thead>
        <tr>
          <th>名称</th>
          <th>状态</th>
          <th>账期 / 币种</th>
          <th v-if="canWrite">操作</th>
        </tr>
      </thead>
      <tbody>
        <tr v-if="items.length === 0">
          <td :colspan="canWrite ? 4 : 3" class="muted">还没有租户</td>
        </tr>
        <tr v-for="item in items" :key="item.id">
          <td>{{ item.name }}</td>
          <td><span class="badge" :class="item.status === 'active' ? 'on' : 'off'">{{ item.status === 'active' ? '启用' : '停用' }}</span></td>
          <td class="muted">{{ item.billing_cycle || 'monthly' }} · {{ item.settlement_currency || 'CNY' }}</td>
          <td v-if="canWrite">
            <button class="btn link" type="button" @click="startEdit(item)">编辑</button>
            <button class="btn link" type="button" @click="toggle(item)">{{ item.status === 'active' ? '停用' : '启用' }}</button>
          </td>
        </tr>
      </tbody>
    </table>
  </section>
</template>

<script setup>
import { computed, onMounted, reactive, ref } from 'vue'
import { api } from '../api'
import { hasCap, session } from '../auth'

const items = ref([])
const error = ref('')
const notice = ref('')
const editing = ref(false)
const saving = ref(false)
const canWrite = computed(() => hasCap('tenant.write'))
const canCreate = computed(() => canWrite.value && session.data_scope?.type !== 'tenant')
const form = reactive({ id: null, name: '', status: 'active', billing_cycle: 'monthly', settlement_currency: 'CNY' })

async function load() {
  error.value = ''
  const data = await api.listTenants()
  items.value = data.items || []
}

function startCreate() {
  notice.value = ''
  Object.assign(form, { id: null, name: '', status: 'active', billing_cycle: 'monthly', settlement_currency: 'CNY' })
  editing.value = true
}

function startEdit(item) {
  notice.value = ''
  Object.assign(form, {
    id: item.id,
    name: item.name,
    status: item.status,
    billing_cycle: item.billing_cycle || 'monthly',
    settlement_currency: item.settlement_currency || 'CNY',
  })
  editing.value = true
}

async function save() {
  saving.value = true
  error.value = ''
  notice.value = ''
  try {
    const body = {
      name: form.name,
      status: form.status,
      billing_cycle: form.billing_cycle,
      settlement_currency: form.settlement_currency,
    }
    if (form.id) await api.updateTenant(form.id, body)
    else await api.createTenant(body)
    editing.value = false
    notice.value = '已保存'
    await load()
  } catch (e) {
    error.value = e.message
  } finally {
    saving.value = false
  }
}

async function toggle(item) {
  const next = item.status === 'active' ? 'disabled' : 'active'
  const tip = next === 'disabled' ? `停用租户「${item.name}」后其下 Key 立即不可用，确定？` : `启用租户「${item.name}」？`
  if (!confirm(tip)) return
  error.value = ''
  notice.value = ''
  try {
    await api.updateTenant(item.id, {
      name: item.name,
      status: next,
      billing_cycle: item.billing_cycle,
      settlement_currency: item.settlement_currency,
    })
    notice.value = next === 'disabled' ? '已停用' : '已启用'
    await load()
  } catch (e) {
    error.value = e.message
  }
}

onMounted(async () => {
  try { await load() } catch (e) { error.value = e.message }
})
</script>
