<template>
  <section class="card">
    <div v-if="error" class="alert err">{{ error }}</div>

    <div class="toolbar">
      <button
        v-for="tab in tabs"
        :key="tab.id"
        class="btn secondary btn-sm"
        type="button"
        :class="{ on: mode === tab.id }"
        @click="switchMode(tab.id)"
      >{{ tab.label }}</button>
      <Can cap="token.write">
        <button class="btn" type="button" @click="toggleForm">
          {{ mode === 'token' ? '登记前缀/哈希' : '登记 IP/CIDR' }}
        </button>
      </Can>
    </div>

    <DraftFormModal
      :track="tokenRecord"
      :open="editing && mode === 'token'"
      title="登记前缀或哈希"
      subtitle="写入后新请求立即拒绝。草稿不保存完整密钥。"
      label="Token 黑名单"
      :dirty="tokenDirty"
      :resumed="formResumed"
    >
    <form v-if="mode === 'token'" class="inset-form" @submit.prevent="saveToken">
      <div class="grid2">
        <div>
          <label>类型</label>
          <select v-model="tokenForm.kind">
            <option value="prefix">前缀</option>
            <option value="hash">哈希</option>
          </select>
        </div>
        <div>
          <label>{{ tokenForm.kind === 'hash' ? 'SHA-256 哈希（64 位）' : 'token_prefix（sk- 后约 12 位）' }}</label>
          <input v-if="tokenForm.kind === 'hash'" v-model="tokenForm.token_hash" required maxlength="64" class="mono" />
          <input v-else v-model="tokenForm.token_prefix" required maxlength="32" class="mono" />
        </div>
        <div>
          <label>原因（可选）</label>
          <input v-model="tokenForm.reason" maxlength="255" placeholder="泄漏 / 风控" />
        </div>
        <div>
          <label>TTL 秒（空=永不过期）</label>
          <input v-model="tokenForm.ttl_sec" type="number" min="0" placeholder="0" />
        </div>
      </div>
      <div class="actions" style="margin-top: 14px;">
        <button class="btn secondary" type="button" @click="tokenRecord.askClose()">取消</button>
        <button class="btn" type="submit" :disabled="saving">写入</button>
      </div>
    </form>
    </DraftFormModal>

    <DraftFormModal
      :track="ipRecord"
      :open="editing && mode === 'ip'"
      title="登记 IP 或 CIDR"
      subtitle="写入后网关约数秒内生效。"
      label="IP 黑名单"
      :dirty="ipDirty"
      :resumed="formResumed"
    >
    <form v-if="mode === 'ip'" class="inset-form" @submit.prevent="saveIP">
      <div class="grid2">
        <div>
          <label>IP 或 CIDR</label>
          <input v-model="ipForm.cidr" required maxlength="64" class="mono" placeholder="203.0.113.10 或 10.0.0.0/8" />
        </div>
        <div>
          <label>原因（可选）</label>
          <input v-model="ipForm.reason" maxlength="255" placeholder="扫描 / 滥用" />
        </div>
        <div>
          <label>TTL 秒（空=永不过期）</label>
          <input v-model="ipForm.ttl_sec" type="number" min="0" placeholder="0" />
        </div>
      </div>
      <div class="actions" style="margin-top: 14px;">
        <button class="btn secondary" type="button" @click="ipRecord.askClose()">取消</button>
        <button class="btn" type="submit" :disabled="saving">写入</button>
      </div>
    </form>
    </DraftFormModal>

    <table v-if="mode === 'token'">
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
        <tr v-if="tokenItems.length === 0">
          <td :colspan="canWrite ? 7 : 6" class="muted">没有黑名单条目。从 API Key 页拉黑，或在这里登记前缀/哈希。</td>
        </tr>
        <tr v-for="item in tokenItems" :key="item.id">
          <td>{{ item.kind }}</td>
          <td class="mono">{{ item.token_prefix ? 'sk-' + item.token_prefix + '…' : '—' }}</td>
          <td class="mono">{{ item.token_hash || '—' }}</td>
          <td class="muted">{{ item.reason || '—' }}</td>
          <td class="muted">{{ item.expire_at ? formatTime(item.expire_at) : '不过期' }}</td>
          <td class="muted">{{ formatTime(item.created_at) }}</td>
          <td v-if="canWrite">
            <button class="btn link" type="button" @click="liftToken(item)">解除</button>
          </td>
        </tr>
      </tbody>
    </table>

    <table v-else>
      <thead>
        <tr>
          <th>CIDR</th>
          <th>原因</th>
          <th>过期</th>
          <th>写入时间</th>
          <th v-if="canWrite">操作</th>
        </tr>
      </thead>
      <tbody>
        <tr v-if="ipItems.length === 0">
          <td :colspan="canWrite ? 5 : 4" class="muted">没有 IP 黑名单。登记精确 IP 或 CIDR；网关在 Key 白名单之前拦截。</td>
        </tr>
        <tr v-for="item in ipItems" :key="item.id">
          <td class="mono">{{ item.cidr }}</td>
          <td class="muted">{{ item.reason || '—' }}</td>
          <td class="muted">{{ item.expire_at ? formatTime(item.expire_at) : '不过期' }}</td>
          <td class="muted">{{ formatTime(item.created_at) }}</td>
          <td v-if="canWrite">
            <button class="btn link" type="button" @click="liftIP(item)">解除</button>
          </td>
        </tr>
      </tbody>
    </table>
    <DraftDock :drafts="formDrafts" :hidden="formAnyOpen" @open="pageDraft.resume" @drop="pageDraft.drop" />
  </section>
</template>

<script setup>
import { computed, onMounted, reactive, ref } from 'vue'
import { api } from '../api'
import { hasCap } from '../auth'
import Can from '../components/Can.vue'
import DraftDock from '../components/DraftDock.vue'
import DraftFormModal from '../components/DraftFormModal.vue'
import { useDraftPage } from '../composables/formDraft'
import { useConfirm } from '../composables/useConfirm'
import { useToast } from '../composables/useToast'

const { ask: askConfirm } = useConfirm()
const toast = useToast()

const tabs = [
  { id: 'token', label: 'Token' },
  { id: 'ip', label: 'IP' },
]
const mode = ref('token')
const tokenItems = ref([])
const ipItems = ref([])
const error = ref('')
const editing = ref(false)
const saving = ref(false)
const canWrite = computed(() => hasCap('token.write'))
const tokenForm = reactive({ kind: 'prefix', token_hash: '', token_prefix: '', reason: '', ttl_sec: '' })
const ipForm = reactive({ cidr: '', reason: '', ttl_sec: '' })
const pageDraft = useDraftPage('blacklist')
const formDrafts = pageDraft.drafts
const formResumed = pageDraft.resumed
const formAnyOpen = pageDraft.anyOpen
const tokenRecord = pageDraft.track({
  kind: 'token',
  open: editing,
  isOpen: () => editing.value && mode.value === 'token',
  slot: () => 'token:new',
  payload: () => ({ ...tokenForm }),
  title: () => '登记前缀或哈希',
  hint: () => tokenForm.token_prefix || tokenForm.token_hash || '',
  apply(payload) {
    mode.value = 'token'
    Object.assign(tokenForm, { kind: 'prefix', token_hash: '', token_prefix: '', reason: '', ttl_sec: '' }, payload)
  },
})
const tokenDirty = tokenRecord.dirty
const ipRecord = pageDraft.track({
  kind: 'ip',
  open: editing,
  isOpen: () => editing.value && mode.value === 'ip',
  slot: () => 'ip:new',
  payload: () => ({ ...ipForm }),
  title: () => '登记 IP 或 CIDR',
  hint: () => ipForm.cidr || '',
  apply(payload) {
    mode.value = 'ip'
    Object.assign(ipForm, { cidr: '', reason: '', ttl_sec: '' }, payload)
  },
})
const ipDirty = ipRecord.dirty

function resetToken() {
  Object.assign(tokenForm, { kind: 'prefix', token_hash: '', token_prefix: '', reason: '', ttl_sec: '' })
}
function resetIP() {
  Object.assign(ipForm, { cidr: '', reason: '', ttl_sec: '' })
}
function toggleForm() {
  if (editing.value) {
    ;(mode.value === 'token' ? tokenRecord : ipRecord).askClose()
    return
  }
  if (mode.value === 'token') tokenRecord.openFresh(resetToken)
  else ipRecord.openFresh(resetIP)
}

function formatTime(v) {
  if (!v) return '—'
  return String(v).replace('T', ' ').slice(0, 19)
}

function switchMode(id) {
  if (id === mode.value) return
  pageDraft.requestLeave(() => {
    mode.value = id
    editing.value = false
    error.value = ''
  })
}

async function loadToken() {
  const data = await api.listTokenBlacklist()
  tokenItems.value = data.items || []
}

async function loadIP() {
  const data = await api.listIPBlacklist()
  ipItems.value = data.items || []
}

async function load() {
  if (mode.value === 'token') await loadToken()
  else await loadIP()
}

async function saveToken() {
  saving.value = true
  try {
    const body = {
      kind: tokenForm.kind,
      reason: tokenForm.reason,
      ttl_sec: tokenForm.ttl_sec ? Number(tokenForm.ttl_sec) : 0,
    }
    if (tokenForm.kind === 'hash') body.token_hash = tokenForm.token_hash.trim()
    else body.token_prefix = tokenForm.token_prefix.trim()
    await api.addTokenBlacklist(body)
    tokenRecord.settle()
    editing.value = false
    tokenForm.token_hash = ''
    tokenForm.token_prefix = ''
    tokenForm.reason = ''
    tokenForm.ttl_sec = ''
    toast.success('已写入黑名单，新请求立即拒绝')
    await loadToken()
  } catch (e) {
    toast.error(e)
  } finally {
    saving.value = false
  }
}

async function saveIP() {
  saving.value = true
  try {
    await api.addIPBlacklist({
      cidr: ipForm.cidr.trim(),
      reason: ipForm.reason,
      ttl_sec: ipForm.ttl_sec ? Number(ipForm.ttl_sec) : 0,
    })
    ipRecord.settle()
    editing.value = false
    ipForm.cidr = ''
    ipForm.reason = ''
    ipForm.ttl_sec = ''
    toast.success('已写入 IP 黑名单，网关约数秒内生效')
    await loadIP()
  } catch (e) {
    toast.error(e)
  } finally {
    saving.value = false
  }
}

async function liftToken(item) {
  const target = item.token_prefix ? `sk-${item.token_prefix}…` : (item.token_hash || `#${item.id}`)
  const ok = await askConfirm({
    level: 'caution',
    title: '解除 Key 黑名单',
    message: `解除对 ${target} 的拉黑。`,
    impact: ['解除后该哈希/前缀不再被 403 BLACKLISTED 拦截', '可以重新拉黑'],
    confirmText: '确认解除',
  })
  if (!ok) return
  try {
    await api.deleteTokenBlacklist(item.id)
    toast.success('已解除')
    await loadToken()
  } catch (e) {
    toast.error(e)
  }
}

async function liftIP(item) {
  const ok = await askConfirm({
    level: 'caution',
    title: '解除 IP 黑名单',
    message: `解除对 ${item.cidr || `#${item.id}`} 的拉黑。`,
    impact: ['解除后该 IP/CIDR 不再被 403 BLACKLISTED 拦截', '可以重新拉黑'],
    confirmText: '确认解除',
  })
  if (!ok) return
  try {
    await api.deleteIPBlacklist(item.id)
    toast.success('已解除')
    await loadIP()
  } catch (e) {
    toast.error(e)
  }
}

onMounted(async () => {
  try {
    await Promise.all([loadToken(), loadIP()])
  } catch (e) {
    error.value = e.message
  }
})
</script>
