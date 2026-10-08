<template>
  <section class="card">
    <div v-if="error" class="alert err">{{ error }}</div>
    <div class="toolbar" v-if="canPickTenant">
      <label class="inline-filter">
        租户
        <TenantSelect v-model="tenantId" :tenants="tenants" required placeholder="选择租户" />
      </label>
    </div>
  </section>

  <section class="hero-row" v-if="guide.tenant">
    <article class="hero-card">
      <div class="stat-kicker">结算方式</div>
      <div class="hero-money">{{ guide.tenant.billing_mode_label }}</div>
      <p class="muted tiny">{{ guide.tenant.settlement_currency }} · {{ statusLabel(guide.tenant.status) }} · {{ guide.tenant.fail_charge_label || '失败免计费' }}</p>
    </article>
    <article class="hero-card">
      <div class="stat-kicker">出账周期</div>
      <div class="hero-money">{{ cycleLabel(guide.tenant.billing_cycle) }}</div>
      <p class="muted tiny">计量 {{ windowLabel(guide.tenant.metering_window) }}，不是每小时一张账单。</p>
    </article>
    <article class="hero-card">
      <div class="stat-kicker">宽限</div>
      <div class="hero-money">{{ guide.tenant.grace_days == null ? '默认' : guide.tenant.grace_days + ' 天' }}</div>
      <p class="muted tiny">宽限期内仍可过闸门；停用后不能 Freeze。</p>
    </article>
  </section>

  <section class="card" v-if="guide.rules">
    <h2 class="section-label" style="margin-top:0;">口径</h2>
    <ul class="muted" style="padding-left:18px; line-height:1.7;">
      <li v-for="(r, i) in guide.rules" :key="i">{{ r }}</li>
    </ul>
  </section>

  <section class="card">
    <h2 class="section-label" style="margin-top:0;">计费项</h2>
    <div class="table-wrap">
      <table>
        <thead>
          <tr>
            <th>SKU</th>
            <th>类型</th>
            <th>计费</th>
            <th>单位</th>
            <th class="num">刊例</th>
          </tr>
        </thead>
        <tbody>
          <tr v-if="!(guide.items || []).length">
            <td colspan="5" class="muted">还没有在售 SKU。</td>
          </tr>
          <tr v-for="item in guide.items || []" :key="item.id">
            <td>
              <div>{{ item.name }}</div>
              <div class="muted tiny mono">{{ item.sku_code }}</div>
            </td>
            <td>{{ typeLabel(item.resource_type) }}</td>
            <td>{{ item.billing_mode === 'subscription' ? '包月' : '按量' }}</td>
            <td>{{ item.bill_unit_label || billUnitLabel(item.bill_unit) }}</td>
            <td class="num money">{{ priceText(item) }}</td>
          </tr>
        </tbody>
      </table>
    </div>
  </section>

  <section class="card" v-if="(guide.wallets || []).length">
    <h2 class="section-label" style="margin-top:0;">当前免费 / 套餐额度</h2>
    <p class="muted tiny">剩余金额到期清零。超额按上面的单位继续按量计费。</p>
    <div class="table-wrap">
      <table>
        <thead>
          <tr>
            <th>类型</th>
            <th class="num">剩余</th>
            <th>到期</th>
            <th>状态</th>
          </tr>
        </thead>
        <tbody>
          <tr v-for="(w, i) in guide.wallets" :key="i">
            <td>{{ w.kind === 'bundle' ? '套餐包' : '赠送' }}</td>
            <td class="num money">{{ w.remaining }}</td>
            <td class="muted tiny">{{ w.expire_at }}</td>
            <td>{{ w.status }}</td>
          </tr>
        </tbody>
      </table>
    </div>
  </section>
</template>

<script setup>
import { onMounted, ref, watch } from 'vue'
import { api } from '../api'
import { hasCap, session } from '../auth'
import TenantSelect from '../components/TenantSelect.vue'
import { cycleLabel, windowLabel } from '../billing-cycle'
import { billUnitLabel } from '../bill-unit'
import { toMillionPrice } from '../token-price'

const error = ref('')
const tenants = ref([])
const tenantId = ref('')
const guide = ref({})
const canPickTenant = hasCap('tenant.read') && session.data_scope?.type !== 'tenant'

function typeLabel(t) {
  return { token: 'Token', compute: 'GPU', storage: '存储', network: '网络' }[t] || t
}
function statusLabel(s) {
  if (s === 'grace_period') return '宽限中'
  if (s === 'suspended') return '已停用'
  return '正常'
}
function priceText(item) {
  const p = item.price || {}
  if (!p.has_published) return '待发布'
  if (item.resource_type === 'token') return `${toMillionPrice(p.input_price)} / ${toMillionPrice(p.output_price)}`
  if (Number(p.unit_price || 0) > 0) return Number(p.unit_price).toFixed(4)
  return '—'
}

async function load() {
  error.value = ''
  const q = tenantId.value ? `tenant_id=${encodeURIComponent(tenantId.value)}` : ''
  guide.value = await api.billingGuide(q)
}

watch(tenantId, () => { if (tenantId.value) load().catch((e) => { error.value = e.message }) })

onMounted(async () => {
  if (canPickTenant) {
    try {
      tenants.value = (await api.listTenants()).items || []
      if (tenants.value[0]) tenantId.value = String(tenants.value[0].id)
    } catch (e) {
      error.value = e.message
    }
  } else {
    await load().catch((e) => { error.value = e.message })
  }
})
</script>
