<template>
  <section class="card">
    <p class="lead tight">可用是还能花的钱，冻结是请求还没结算的估额。入账请到充值或订单页，确认到账后账本会出现 TOPUP。</p>
    <div v-if="error" class="alert err">{{ error }}</div>
    <div class="hint-row">
      余额只认账户表。
      <router-link v-if="canRecharge" class="usage-link" to="/recharges">去充值</router-link>
    </div>

    <div v-if="!items.length && !loading" class="empty-board" style="padding: 28px 8px;">
      <p class="lead">还没有账户。先建一个租户，或等第一次 Freeze 时自动开户（余额为 0）。</p>
    </div>

    <div class="account-grid">
      <article v-for="item in items" :key="item.account_id" class="account-card">
        <header class="account-card-head">
          <div>
            <div class="account-name">{{ item.tenant_name || ('租户 #' + item.tenant_id) }}</div>
            <div class="muted tiny mono">#{{ item.account_id }} · {{ item.currency }}</div>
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
        <div class="muted tiny">账面 {{ formatMoney(item.available_credit) }} · 可花 = 账面 − 冻结</div>
      </article>
    </div>
  </section>
</template>

<script setup>
import { computed, onMounted, ref } from 'vue'
import { api } from '../api'
import { hasCap } from '../auth'

const items = ref([])
const error = ref('')
const loading = ref(false)
const canRecharge = computed(() => hasCap('recharge.read'))

function formatMoney(v) {
  const n = Number(v)
  if (Number.isFinite(n)) return n.toFixed(4)
  return v || '0.0000'
}

function mixPct(item) {
  const avail = Number(item.available_credit) || 0
  const frozen = Number(item.frozen_credit) || 0
  if (avail <= 0) return 0
  return Math.max(4, Math.round(((avail - frozen) / avail) * 100))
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
