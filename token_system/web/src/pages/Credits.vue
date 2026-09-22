<template>
  <section class="hero-row">
    <article class="hero-card">
      <div class="stat-kicker">赠送剩余</div>
      <div class="hero-money">{{ formatMoney(giftSum) }}</div>
      <p class="muted tiny">未用完到期作废，不结转到下一账期。</p>
    </article>
    <article class="hero-card">
      <div class="stat-kicker">套餐剩余</div>
      <div class="hero-money">{{ formatMoney(bundleSum) }}</div>
      <p class="muted tiny">FIFO 消耗。扣完再冻现金。</p>
    </article>
    <article class="hero-card">
      <div class="stat-kicker">有效额度条数</div>
      <div class="hero-money">{{ activeCount }}</div>
      <p class="muted tiny">Freeze 仍冻现金+信用，避免赠送虚高超卖。</p>
    </article>
  </section>

  <section class="card">
    <div v-if="error" class="alert err">{{ error }}</div>
    <div v-if="notice" class="alert ok">{{ notice }}</div>
    <div class="toolbar">
      <Can cap="credit.grant">
        <button class="btn" type="button" @click="startGrant">发放赠送</button>
      </Can>
      <label v-if="canPickTenant" class="inline-filter">
        租户
        <TenantSelect v-model="tenantId" :tenants="tenants" clearable empty-label="全部租户" placeholder="全部租户" />
      </label>
    </div>
    <form v-if="editing" class="inset-form" @submit.prevent="save">
      <div class="grid2">
        <div v-if="canPickTenant">
          <label>租户</label>
          <TenantSelect v-model="form.tenant_id" :tenants="tenants" required placeholder="选择租户" />
        </div>
        <div>
          <label>金额（结算币种）</label>
          <input v-model="form.remaining" inputmode="decimal" required placeholder="例如 10" />
        </div>
        <div>
          <label>到期时间</label>
          <input v-model="form.expire_at" type="datetime-local" required />
          <p class="muted tiny">必须设置到期。过期剩余清零，不会滚入下一账期。</p>
        </div>
      </div>
      <div class="actions" style="margin-top:14px;">
        <button class="btn secondary" type="button" @click="editing = false">取消</button>
        <button class="btn" type="submit" :disabled="saving">发放</button>
      </div>
    </form>
    <div class="table-wrap">
      <table>
        <thead>
          <tr>
            <th>类型</th>
            <th class="num">剩余</th>
            <th>币种</th>
            <th>到期</th>
            <th>状态</th>
          </tr>
        </thead>
        <tbody>
          <tr v-if="!items.length">
            <td colspan="5" class="muted">还没有赠送或套餐额度。有额度时 CHARGE 先耗赠送。</td>
          </tr>
          <tr v-for="item in items" :key="item.id">
            <td>{{ kindLabel(item.kind) }}</td>
            <td class="num money">{{ formatMoney(item.remaining) }}</td>
            <td class="muted">{{ item.currency }}</td>
            <td class="muted tiny">{{ formatTime(item.expire_at) }}</td>
            <td><span class="badge" :class="item.status === 'active' ? 'on' : 'off'">{{ item.status === 'active' ? '有效' : '已过期' }}</span></td>
          </tr>
        </tbody>
      </table>
    </div>
  </section>
</template>

<script setup>
import { computed, onMounted, reactive, ref, watch } from 'vue'
import { api } from '../api'
import { hasCap, session } from '../auth'
import Can from '../components/Can.vue'
import TenantSelect from '../components/TenantSelect.vue'

const items = ref([])
const tenants = ref([])
const tenantId = ref('')
const error = ref('')
const notice = ref('')
const editing = ref(false)
const saving = ref(false)
const canPickTenant = computed(() => hasCap('tenant.read') && session.data_scope?.type !== 'tenant')
const form = reactive({ tenant_id: '', remaining: '', expire_at: '' })

const giftSum = computed(() => sumKind('gift'))
const bundleSum = computed(() => sumKind('bundle'))
const activeCount = computed(() => items.value.filter((x) => x.status === 'active').length)

function sumKind(kind) {
  return items.value.filter((x) => x.kind === kind && x.status === 'active').reduce((n, x) => n + Number(x.remaining || 0), 0)
}
function kindLabel(k) {
  return k === 'bundle' ? '套餐包' : '赠送'
}
function formatMoney(v) {
  const n = Number(v)
  if (!Number.isFinite(n)) return '0.00'
  return n.toFixed(2)
}
function formatTime(v) {
  if (!v) return '—'
  const d = new Date(v)
  if (Number.isNaN(d.getTime())) return v
  return d.toLocaleString()
}
function defaultExpire() {
  const d = new Date()
  d.setMonth(d.getMonth() + 1)
  d.setMinutes(d.getMinutes() - d.getTimezoneOffset())
  return d.toISOString().slice(0, 16)
}

function startGrant() {
  notice.value = ''
  form.tenant_id = tenantId.value || (tenants.value[0] ? String(tenants.value[0].id) : '')
  form.remaining = ''
  form.expire_at = defaultExpire()
  editing.value = true
}

async function save() {
  saving.value = true
  error.value = ''
  notice.value = ''
  try {
    const expire = new Date(form.expire_at)
    await api.grantCredit({
      tenant_id: Number(form.tenant_id || session.data_scope?.tenant_id),
      kind: 'gift',
      remaining: form.remaining,
      expire_at: expire.toISOString(),
    })
    editing.value = false
    notice.value = '已发放。未用完到期作废。'
    await load()
  } catch (e) {
    error.value = e.message
  } finally {
    saving.value = false
  }
}

async function load() {
  error.value = ''
  const q = new URLSearchParams()
  if (tenantId.value) q.set('tenant_id', tenantId.value)
  const data = await api.listCredits(q.toString())
  items.value = data.items || []
}

watch(tenantId, () => { load().catch((e) => { error.value = e.message }) })

onMounted(async () => {
  if (hasCap('tenant.read')) {
    try { tenants.value = (await api.listTenants()).items || [] } catch { tenants.value = [] }
  }
  await load()
})
</script>
