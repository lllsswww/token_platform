<template>
  <section class="card">
    <p class="lead tight">
      平台黑名单按哈希或前缀拦截。Auth 在缓存命中前先查；命中返回 403 BLACKLISTED，不转发。解除后新请求按 Token 当前状态走。
    </p>
    <div v-if="error" class="alert err">{{ error }}</div>
    <div v-if="notice" class="alert ok">{{ notice }}</div>

    <div class="toolbar">
      <Can cap="token.write">
        <button class="btn" type="button" @click="editing = !editing">登记前缀/哈希</button>
      </Can>
    </div>

    <form v-if="editing" class="inset-form" @submit.prevent="save">
      <div class="grid2">
        <div>
          <label>类型</label>
          <select v-model="form.kind">
            <option value="prefix">前缀</option>
            <option value="hash">哈希</option>
          </select>
        </div>
        <div>
          <label>{{ form.kind === 'hash' ? 'SHA-256 哈希（64 位）' : 'token_prefix（sk- 后约 12 位）' }}</label>
          <input v-if="form.kind === 'hash'" v-model="form.token_hash" required maxlength="64" class="mono" />
          <input v-else v-model="form.token_prefix" required maxlength="32" class="mono" />
        </div>
        <div>
          <label>原因（可选）</label>
          <input v-model="form.reason" maxlength="255" placeholder="泄漏 / 风控" />
        </div>
        <div>
          <label>TTL 秒（空=永不过期）</label>
          <input v-model="form.ttl_sec" type="number" min="0" placeholder="0" />
        </div>
      </div>
      <div class="actions" style="margin-top: 14px;">
        <button class="btn secondary" type="button" @click="editing = false">取消</button>
        <button class="btn" type="submit" :disabled="saving">写入</button>
      </div>
    </form>

    <table>
      <thead>
        <tr>
          <th>类型</th>
          <th>前缀</th>
          <th>哈希</th>
          <th>原因</th>
          <th>过期</th>
          <th>写入时间</th>
          <th v-if="canWrite">操作</th>
        </tr>
      </thead>
      <tbody>
        <tr v-if="items.length === 0">
          <td :colspan="canWrite ? 7 : 6" class="muted">没有黑名单条目。从 API Key 页拉黑，或在这里登记前缀/哈希。</td>
        </tr>
        <tr v-for="item in items" :key="item.id">
          <td>{{ item.kind }}</td>
          <td class="mono">{{ item.token_prefix ? 'sk-' + item.token_prefix + '…' : '—' }}</td>
          <td class="mono">{{ item.token_hash || '—' }}</td>
          <td class="muted">{{ item.reason || '—' }}</td>
          <td class="muted">{{ item.expire_at ? formatTime(item.expire_at) : '不过期' }}</td>
          <td class="muted">{{ formatTime(item.created_at) }}</td>
          <td v-if="canWrite">
            <button class="btn link" type="button" @click="lift(item)">解除</button>
          </td>
        </tr>
      </tbody>
    </table>
  </section>
</template>

<script setup>
import { computed, onMounted, reactive, ref } from 'vue'
import { api } from '../api'
import { hasCap } from '../auth'
import Can from '../components/Can.vue'

const items = ref([])
const error = ref('')
const notice = ref('')
const editing = ref(false)
const saving = ref(false)
const canWrite = computed(() => hasCap('token.write'))
const form = reactive({ kind: 'prefix', token_hash: '', token_prefix: '', reason: '', ttl_sec: '' })

function formatTime(v) {
  if (!v) return '—'
  return String(v).replace('T', ' ').slice(0, 19)
}

async function load() {
  const data = await api.listTokenBlacklist()
  items.value = data.items || []
}

async function save() {
  saving.value = true
  error.value = ''
  notice.value = ''
  try {
    const body = {
      kind: form.kind,
      reason: form.reason,
      ttl_sec: form.ttl_sec ? Number(form.ttl_sec) : 0,
    }
    if (form.kind === 'hash') body.token_hash = form.token_hash.trim()
    else body.token_prefix = form.token_prefix.trim()
    await api.addTokenBlacklist(body)
    editing.value = false
    form.token_hash = ''
    form.token_prefix = ''
    form.reason = ''
    form.ttl_sec = ''
    notice.value = '已写入黑名单，新请求立即拒绝'
    await load()
  } catch (e) {
    error.value = e.message
  } finally {
    saving.value = false
  }
}

async function lift(item) {
  if (!confirm('解除后该哈希/前缀不再被 403 BLACKLISTED 拦截，确定？')) return
  error.value = ''
  notice.value = ''
  try {
    await api.deleteTokenBlacklist(item.id)
    notice.value = '已解除'
    await load()
  } catch (e) {
    error.value = e.message
  }
}

onMounted(async () => {
  try { await load() } catch (e) { error.value = e.message }
})
</script>
