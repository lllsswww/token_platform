<template>
  <section class="card">
    <p class="lead tight">开通成功后的实例。GPU 的 instance_id 与算力层相同，不会再抄一套状态机。连线来自绑定表。</p>
    <div v-if="error" class="alert err">{{ error }}</div>
    <div class="toolbar">
      <label class="inline-filter">
        类型
        <select v-model="typeFilter" @change="reload">
          <option value="">全部</option>
          <option value="token">Token</option>
          <option value="compute">GPU</option>
          <option value="storage">存储</option>
          <option value="network">网络</option>
        </select>
      </label>
      <router-link class="usage-link" to="/provisioning">开通任务</router-link>
    </div>
    <div v-if="!items.length" class="empty-board" style="padding:28px 8px;">
      <p class="lead">还没有资源。先到目录下单 GPU 或 Token 能力，支付后会自动出现在这里。</p>
    </div>
    <div class="sku-grid">
      <article v-for="item in items" :key="item.instance_id" class="sku-card">
        <header class="sku-card-head">
          <div>
            <div class="sku-type">{{ typeLabel(item.resource_type) }}</div>
            <div class="account-name">{{ item.sku_name || item.sku_code }}</div>
            <div class="muted tiny mono">{{ item.instance_id }}</div>
          </div>
          <span class="badge" :class="item.status === 'RUNNING' ? 'on' : (item.status === 'FAILED' ? 'danger-badge' : 'warn')">{{ statusLabel(item.status) }}</span>
        </header>
        <div v-if="item.bindings?.length" class="bind-graph">
          <span class="muted tiny">绑定</span>
          <span v-for="b in item.bindings" :key="b.id" class="bind-node">{{ b.bind_type }} → {{ shortId(b.bind_instance_id) }}</span>
        </div>
        <p class="muted tiny">开通 {{ item.provisioning_id }}</p>
      </article>
    </div>
  </section>
</template>

<script setup>
import { onMounted, ref } from 'vue'
import { api } from '../api'

const items = ref([])
const error = ref('')
const typeFilter = ref('')

function shortId(id) {
  if (!id) return ''
  return id.length > 14 ? id.slice(0, 12) + '…' : id
}
function typeLabel(t) {
  return { token: 'Token', compute: 'GPU', storage: '存储', network: '网络' }[t] || t
}
function statusLabel(s) {
  return { CREATING: '开通中', RUNNING: '运行中', RELEASED: '已释放', FAILED: '失败' }[s] || s
}

async function reload() {
  error.value = ''
  try {
    const q = typeFilter.value ? `resource_type=${encodeURIComponent(typeFilter.value)}` : ''
    const data = await api.listResources(q)
    items.value = data.items || []
  } catch (e) {
    error.value = e.message
  }
}

onMounted(reload)
</script>
