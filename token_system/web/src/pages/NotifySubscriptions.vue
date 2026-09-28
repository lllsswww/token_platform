<template>
  <section class="card">
    <div class="toolbar">
      <button class="btn secondary btn-sm" type="button" :disabled="loading" @click="refresh">刷新</button>
      <span class="muted tiny">站内信始终写入。飞书地址只保存在服务端，页面不回显完整地址。</span>
    </div>
    <div v-if="error" class="alert err">{{ error }}</div>
    <div v-if="notice" class="alert ok">{{ notice }}</div>
    <div v-for="group in groups" :key="group.name" style="margin-bottom:18px;">
      <h2 style="font-size:1rem;margin:0 0 8px;">{{ group.name }}</h2>
      <table class="data">
        <thead>
          <tr><th>事件</th><th>渠道</th><th>状态</th><th></th></tr>
        </thead>
        <tbody>
          <tr v-for="row in group.rows" :key="row.type + row.channel">
            <td>{{ row.type_label }}</td>
            <td>{{ row.channel_label }}</td>
            <td><span class="badge" :class="row.status === 'on' ? 'on' : 'off'">{{ row.status === 'on' ? '开' : '关' }}</span></td>
            <td>
              <span v-if="row.locked" class="muted tiny">始终开启</span>
              <button v-else-if="canWrite" class="btn secondary btn-sm" type="button" :disabled="saving" @click="toggle(row)">
                {{ row.status === 'on' ? '关闭' : '打开' }}
              </button>
              <span v-else class="muted tiny">只读</span>
            </td>
          </tr>
        </tbody>
      </table>
    </div>
    <div v-if="canWrite" class="card" style="margin-top:8px;">
      <h2 style="font-size:1rem;margin:0 0 8px;">飞书目的地</h2>
      <p class="muted tiny">{{ feishuConfigured ? '已配置本租户飞书地址。' : '未配置。打开飞书后，未配置的投递会失败，站内信仍然写入。' }}</p>
      <div class="toolbar">
        <label>
          https 地址
          <input v-model="feishuURL" type="url" placeholder="https://" autocomplete="off" />
        </label>
        <button class="btn secondary btn-sm" type="button" :disabled="saving" @click="saveFeishu">保存</button>
        <button class="btn secondary btn-sm" type="button" :disabled="saving || !feishuConfigured" @click="clearFeishu">清除</button>
      </div>
    </div>
    <div v-if="canWrite" style="margin-top:18px;">
      <h2 style="font-size:1rem;margin:0 0 8px;">发送记录</h2>
      <NotifyDeliveries />
    </div>
  </section>
</template>

<script setup>
import { computed, onMounted, ref } from 'vue'
import { api } from '../api'
import { hasCap } from '../auth'
import NotifyDeliveries from './NotifyDeliveries.vue'

const items = ref([])
const error = ref('')
const notice = ref('')
const loading = ref(false)
const saving = ref(false)
const feishuConfigured = ref(false)
const feishuURL = ref('')
const canWrite = computed(() => hasCap('notify.write'))

const groupOrder = [
  { name: '配额', match: (t) => t.startsWith('quota.') },
  { name: '资金', match: (t) => t.startsWith('billing.') || t.startsWith('bill.') || t.startsWith('recharge.') },
  { name: '开通', match: (t) => t.startsWith('provisioning.') },
  { name: '账号', match: (t) => t.startsWith('kyc.') },
]

const groups = computed(() => groupOrder
  .map((g) => ({ name: g.name, rows: items.value.filter((row) => g.match(row.type)) }))
  .filter((g) => g.rows.length))

async function refresh() {
  loading.value = true
  error.value = ''
  try {
    const data = await api.listNotificationSubs()
    items.value = data.items || []
    feishuConfigured.value = !!data.feishu_configured
  } catch (e) {
    error.value = e.message
  } finally {
    loading.value = false
  }
}

async function toggle(row) {
  saving.value = true
  error.value = ''
  notice.value = ''
  try {
    await api.putNotificationSub({
      type: row.type,
      channel: row.channel,
      status: row.status === 'on' ? 'off' : 'on',
    })
    notice.value = '已保存'
    await refresh()
  } catch (e) {
    error.value = e.message
  } finally {
    saving.value = false
  }
}

async function saveFeishu() {
  saving.value = true
  error.value = ''
  notice.value = ''
  try {
    const data = await api.putFeishuDestination({ url: feishuURL.value.trim() })
    feishuURL.value = ''
    feishuConfigured.value = !!data.configured
    notice.value = data.configured ? '飞书地址已保存' : '飞书地址已清除'
  } catch (e) {
    error.value = e.message
  } finally {
    saving.value = false
  }
}

async function clearFeishu() {
  feishuURL.value = ''
  await saveFeishu()
}

onMounted(refresh)
</script>
