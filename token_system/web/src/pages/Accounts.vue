<template>
  <section class="card">
    <p v-if="!portal" class="lead tight">可用是还能花的钱，冻结是未结算估额。计费模式与信用额度在此只读。</p>
    <div v-if="error" class="alert err">{{ error }}</div>
    <div v-if="notice" class="alert ok">{{ notice }}</div>
    <div v-if="canRecharge" class="hint-row">
      <router-link class="usage-link" to="/recharges">去充值</router-link>
    </div>

    <div v-if="!items.length && !loading" class="empty-board" style="padding: 28px 8px;">
      <p class="lead">{{ portal ? '还没有账户。首次请求时会自动开户。' : '还没有账户。先建租户，或等首次 Freeze 自动开户。' }}</p>
    </div>

    <div class="account-grid">
      <article v-for="item in items" :key="item.account_id" class="account-card">
        <header class="account-card-head">
          <div>
            <div class="account-name">{{ item.tenant_name || ('租户 #' + item.tenant_id) }}</div>
            <div class="muted tiny mono">#{{ item.account_id }} · {{ item.currency }} · {{ modeLabel(item.billing_mode) }}</div>
          </div>
          <span class="badge" :class="item.status === 'active' ? 'on' : 'off'">{{ item.status === 'active' ? '正常' : '停用' }}</span>
        </header>
        <div class="money-pair">
          <div>
            <div class="stat-kicker amt-available">可用</div>
            <div class="stat-value amt-available money">{{ formatMoney(item.spendable) }}</div>
          </div>
          <div>
            <div class="stat-kicker amt-frozen">冻结</div>
            <div class="stat-value amt-frozen money">{{ formatMoney(item.frozen_credit) }}</div>
          </div>
        </div>
        <div class="hold-mix" :title="'账面 ' + formatMoney(item.available_credit)">
          <span class="avail-part" :style="{ width: mixPct(item) + '%' }"></span>
        </div>
        <div class="muted tiny">账面 {{ formatMoney(item.available_credit) }} · 冻结 {{ formatMoney(item.frozen_credit) }} · 信用额度 {{ formatMoney(item.credit_limit) }}</div>
        <form v-if="canBilling && editing === item.account_id" class="inset-form" style="margin-top:12px;" @submit.prevent="saveCredit(item)">
          <label>信用额度</label>
          <input v-model="creditForm" required />
          <div class="actions" style="margin-top:10px;">
            <button class="btn secondary btn-sm" type="button" @click="editing = 0">取消</button>
            <button class="btn btn-sm" type="submit" :disabled="saving">保存额度</button>
          </div>
        </form>
        <button v-else-if="canBilling" class="btn link" type="button" @click="startCredit(item)">改信用额度</button>
      </article>
    </div>
  </section>
</template>

<script setup>
import { computed, onMounted, ref } from 'vue'
import { api } from '../api'
import { hasCap, isTenantScope } from '../auth'

const items = ref([])
const error = ref('')
const notice = ref('')
const loading = ref(false)
const saving = ref(false)
const editing = ref(0)
const creditForm = ref('')
const portal = computed(() => isTenantScope())
const canRecharge = computed(() => hasCap('recharge.write'))
const canBilling = computed(() => hasCap('tenant.billing.write'))

function formatMoney(v) {
  const n = Number(v)
  if (Number.isFinite(n)) return n.toFixed(4)
  return v || '0.0000'
}

function modeLabel(m) {
  return m === 'postpay' ? '后付费' : '预付'
}

function mixPct(item) {
  const avail = Number(item.available_credit) || 0
  const frozen = Number(item.frozen_credit) || 0
  if (avail <= 0) return 0
  return Math.max(4, Math.round(((avail - frozen) / avail) * 100))
}

function startCredit(item) {
  editing.value = item.account_id
  creditForm.value = formatMoney(item.credit_limit)
  notice.value = ''
}

async function saveCredit(item) {
  saving.value = true
  error.value = ''
  notice.value = ''
  try {
    await api.updateAccountCredit(item.account_id, { credit_limit: creditForm.value })
    editing.value = 0
    notice.value = '信用额度已更新'
    await load()
  } catch (e) {
    error.value = e.message
  } finally {
    saving.value = false
  }
}

async function load() {
  loading.value = true
  error.value = ''
  try {
    const data = await api.listAccounts()
    items.value = data.items || []
  } catch (e) {
    error.value = e.message
  } finally {
    loading.value = false
  }
}

onMounted(load)
</script>
