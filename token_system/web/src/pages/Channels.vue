<template>
  <div v-if="canObserve" class="toolbar">
    <div class="kind-switch" role="tablist" aria-label="渠道页面">
      <button type="button" role="tab" :aria-selected="panel !== 'observe'" :class="{ 'is-on': panel !== 'observe' }" @click="panel = 'list'">渠道</button>
      <button type="button" role="tab" :aria-selected="panel === 'observe'" :class="{ 'is-on': panel === 'observe' }" @click="panel = 'observe'">路由状态</button>
    </div>
  </div>
  <RouteObserve v-if="canObserve && panel === 'observe'" />
  <section v-else class="card">
    <div v-if="error && !anyOpen" class="alert err">{{ error }}</div>

    <div v-if="providers.length" class="provider-pick">
      <label for="provider-pick">厂商</label>
      <SearchSelect
        id="provider-pick"
        v-model="selectedCode"
        :options="providerOptions"
        placeholder="请选择厂商"
        search-placeholder="搜索厂商"
        clearable
        empty-label="请选择厂商"
        @change="onPickProvider"
      />
    </div>

    <DataTable
      :columns="columns"
      v-bind="list.bind"
      row-key="id"
      search-placeholder="搜索渠道名称、厂商或 Base URL"
      empty-text="还没有渠道"
      @page="list.goPage"
      @sort="list.sortBy"
      @search="list.search"
      @retry="list.reload"
    >
      <template #toolbar>
        <Can cap="channel.write">
          <button class="btn" type="button" @click="startCreate">导入渠道</button>
        </Can>
      </template>

      <template #cell-name="{ row: item }">
        <span class="name-with-dot">
          <VendorMark v-if="item.provider_code" :code="item.provider_code" />
          <span class="dot" :class="item.health?.color || 'gray'" :title="healthTitle(item)"></span>
          <button class="link-name" type="button" @click="openChannelDetail(item)">{{ item.name }}</button>
        </span>
      </template>
      <template #cell-access="{ row: item }">{{ accessText(item) }}</template>
      <template #cell-base_url="{ row: item }"><span class="mono">{{ item.base_url }}</span></template>
      <template #cell-probe="{ row: item }"><span class="mono muted">{{ probeLabel(item) }}</span></template>
      <template #cell-status="{ row: item }">
        <span class="badge" :class="statusClass(item.status)">{{ statusLabel(item.status) }}</span>
      </template>
      <template #cell-health="{ row: item }">
        <span class="health-label">
          <span class="dot" :class="item.health?.color || 'gray'"></span>
          {{ healthText(item) }}
        </span>
      </template>
      <template #cell-actions="{ row: item }">
        <button class="btn link" type="button" @click="openChannelDetail(item)">详情</button>
        <button class="btn link" type="button" @click="startEdit(item)">编辑</button>
        <button class="btn link" type="button" @click="remove(item)">删除</button>
      </template>
    </DataTable>

    <FormModal
      :open="!!channelDetail"
      :title="channelDetail?.name || '渠道'"
      label="渠道详情"
      :guard="false"
      wide
      @close="channelDetail = null"
    >
      <template v-if="channelDetail">
        <div v-if="error" class="alert err">{{ error }}</div>
        <dl class="prov-dl">
          <dt>名称</dt><dd>{{ channelDetail.name }}</dd>
          <dt>接入方式</dt><dd>{{ accessText(channelDetail) }}</dd>
          <dt>Base URL</dt><dd class="mono">{{ channelDetail.base_url || '—' }}</dd>
          <dt>探活</dt><dd class="mono">{{ probeLabel(channelDetail) }}</dd>
          <dt>状态</dt><dd>{{ statusLabel(channelDetail.status) }}</dd>
          <dt>健康</dt><dd>{{ healthText(channelDetail) }}</dd>
        </dl>
      </template>
      <template v-if="channelDetail" #footer>
        <button v-if="canWrite" class="btn" type="button" @click="startEdit(channelDetail)">编辑</button>
      </template>
    </FormModal>

    <FormModal
      ref="providerModal"
      :open="!!provider"
      :title="provider ? provider.name : '接入渠道'"
      :subtitle="provider ? provider.site : ''"
      label="接入渠道"
      wide
      secret-note
      :dirty="providerDirty"
      :guard="canWrite"
      :resumed="formResumed"
      @close="onProviderClose"
      @draft="onProviderDraft"
      @stay="leave.stay"
    >
      <template v-if="provider">
        <div v-if="error" class="alert err">{{ error }}</div>
        <p class="psp-inline">
          <VendorMark :code="provider.code" />
          <span>{{ provider.name }}</span>
          <span class="badge" :class="provider.channel ? statusClass(provider.channel.status) : 'off'">{{ provider.channel ? statusLabel(provider.channel.status) : '未接入' }}</span>
        </p>
        <template v-if="canWrite">
          <form id="channel-provider-form" @submit.prevent="saveProvider">
            <p v-if="provider.protocol === 'litellm'" class="muted tiny">内部协议转换。厂商密钥留在集群内的转换服务，这里只填网关访问它的内部跳转 Key。上游模型须写成 {{ provider.alias_prefix }}/模型名。价目仍挂在对外模型名上。</p>
            <p v-else class="muted tiny">{{ provider.site }}。探活和超时由模板带上。{{ providerForm.channelId ? '密钥留空表示不修改。' : '请填写密钥。' }}</p>
            <p v-if="provider.protocol === 'litellm' && !provider.configured" class="alert err">内部协议转换未配置，请先设置 LITELLM_BASE_URL。</p>
            <p v-if="sameHostText" class="muted">已有指向该厂商的渠道，可停用以免重复分流：{{ sameHostText }}</p>
            <div class="grid2">
              <div style="grid-column: 1 / -1;">
                <label>Base URL</label>
                <input class="mono" :value="provider.base_url" readonly tabindex="-1" />
              </div>
              <div>
                <label>名称</label>
                <input v-model="providerForm.name" required />
              </div>
              <div v-if="providerForm.channelId">
                <label>状态</label>
                <select v-model="providerForm.status">
                  <option value="enabled">启用</option>
                  <option value="disabled">停用</option>
                  <option v-if="providerForm.status === 'offline'" value="offline">下架</option>
                </select>
              </div>
              <div>
                <label>{{ provider.protocol === 'litellm' ? '内部跳转 Key' : '密钥' }}{{ providerForm.channelId ? '（留空则不修改）' : '' }}</label>
                <input v-model="providerForm.credential" :required="!providerForm.channelId" type="password" autocomplete="new-password" />
              </div>
            </div>
            <div style="margin-top: 12px;">
              <label>模型名称</label>
              <p v-if="provider.protocol === 'litellm'" class="muted tiny">对外模型名给客户和价目使用。上游模型填写转换别名，不能留空。</p>
              <p v-else class="muted tiny">上游模型留空则与模型名称相同。保存后写成公共映射。</p>
              <div v-for="(row, i) in modelRows" :key="i" class="grid2" style="margin-top: 8px;">
                <input v-model="row.id" placeholder="模型名称" />
                <input v-model="row.upstream" :placeholder="provider.protocol === 'litellm' ? provider.alias_prefix + '/模型名' : '上游模型，可空'" />
              </div>
              <button class="btn link" type="button" @click="modelRows.push({ id: '', upstream: '' })">添加一行</button>
            </div>
            <div class="actions" style="margin-top: 10px;">
              <button class="btn secondary" type="button" :disabled="testing" @click="testProvider">测试连接</button>
              <span v-if="testResult" class="muted tiny">{{ testResult }}</span>
            </div>
          </form>
        </template>
        <template v-else>
          <p class="muted tiny">{{ provider.site }}</p>
          <p class="mono">{{ provider.base_url }}</p>
        </template>
      </template>
      <template v-if="provider && canWrite" #footer="{ requestClose }">
        <button class="btn secondary" type="button" @click="requestClose">取消</button>
        <button v-if="providerForm.channelId" class="btn secondary" type="button" @click="removeProvider(provider)">移除</button>
        <button class="btn" type="submit" form="channel-provider-form" :disabled="saving || (provider.protocol === 'litellm' && !provider.configured)">保存</button>
      </template>
    </FormModal>

    <FormModal
      ref="channelModal"
      :open="editing"
      :title="form.id ? '编辑渠道' : '导入渠道'"
      :subtitle="form.id ? '密钥留空表示不修改。' : '保存后写成公共映射，即可调用。'"
      label="渠道"
      wide
      secret-note
      :dirty="channelDirty"
      :resumed="formResumed"
      @close="onChannelClose"
      @draft="onChannelDraft"
      @stay="leave.stay"
    >
      <div v-if="error" class="alert err">{{ error }}</div>
      <form id="channel-import-form" @submit.prevent="save">
        <div class="grid2">
          <div>
            <label>名称</label>
            <input v-model="form.name" required placeholder="local-vllm" />
          </div>
          <div>
            <label>状态</label>
            <select v-model="form.status">
              <option value="enabled">启用</option>
              <option value="offline">下架</option>
              <option value="disabled">停用</option>
            </select>
          </div>
          <div style="grid-column: 1 / -1;">
            <label>Base URL</label>
            <input v-model="form.base_url" required :readonly="form.adapter === 'litellm'" :placeholder="form.adapter === 'litellm' ? '由 LITELLM_BASE_URL 填入' : 'https://api.example.com/v1'" />
            <p v-if="form.adapter === 'litellm'" class="muted tiny">只指向内部协议转换服务。厂商地址写在该服务自己的配置里。</p>
          </div>
          <div>
            <label>上游密钥{{ form.id ? '（留空则不修改）' : '' }}</label>
            <textarea v-if="form.adapter === 'volc_visual'" v-model="form.credential" rows="3" :required="!form.id" :placeholder="form.id ? '留空则不修改' : '第一行 Access Key ID\n第二行 Secret Access Key'" autocomplete="new-password"></textarea>
            <input v-else v-model="form.credential" :required="!form.id" :placeholder="form.id ? '••••••••' : (form.adapter === 'litellm' ? '内部跳转 Key' : 'sk-...')" type="password" autocomplete="new-password" />
          </div>
          <div v-if="form.id && !portal" style="grid-column: 1 / -1;">
            <label>附加密钥</label>
            <p class="muted tiny">最多 8 把。保存后只显示掩码。进程未打开轮换时，网关仍只用主密钥。</p>
            <ul v-if="extraKeys.length">
              <li v-for="row in extraKeys" :key="row.slot">槽 {{ row.slot }} {{ row.credential_mask || '••••••••' }}
                <button class="btn link" type="button" @click="removeExtraKey(row)">删除</button>
              </li>
            </ul>
            <div class="grid2">
              <input v-model="extraKey" type="password" autocomplete="new-password" placeholder="新的附加密钥，只在提交时发送" />
              <button class="btn secondary" type="button" :disabled="extraSaving || !extraKey.trim()" @click="addExtraKey">保存附加密钥</button>
            </div>
          </div>
          <div>
            <label>探活路径</label>
            <input v-model="form.health_path" placeholder="/healthz ，留空则探活站点根路径" />
          </div>
          <div>
            <label>协议适配</label>
            <select v-model="form.adapter" @change="onAdapter">
              <option value="">OpenAI 兼容透传</option>
              <option value="litellm">内部协议转换</option>
              <option value="volc_visual">即梦视觉 volc_visual</option>
            </select>
            <p v-if="form.adapter === 'volc_visual'" class="muted tiny">即梦走火山引擎签名，不接受单个 Bearer 密钥。密钥分两行：Access Key ID，Secret Access Key。不探测站点根路径。超时为 0 时保存为 300 秒。</p>
            <p v-else-if="form.adapter === 'litellm'" class="muted tiny">网关仍做鉴权、冻结和计量。这里的密钥是内部跳转 Key，不是厂商密钥。转发超时必须大于转换服务访问厂商的超时。</p>
          </div>
          <div>
            <label>{{ form.adapter === 'litellm' ? '转发超时（毫秒，必填）' : '转发超时（毫秒，0 用全局默认）' }}</label>
            <input v-model.number="form.timeout_ms" type="number" min="0" max="300000" step="100" />
          </div>
          <div style="grid-column: 1 / -1;">
            <label>额外请求头 JSON（可选）</label>
            <input v-model="form.extra_headers_text" placeholder="{&quot;X-Foo&quot;:&quot;bar&quot;}" />
          </div>
          <div style="grid-column: 1 / -1;">
            <label>熔断策略 JSON（可选，留空用全局默认）</label>
            <input v-model="form.breaker_text" placeholder="{&quot;fail_rate&quot;:0.5,&quot;min_requests&quot;:5,&quot;open_seconds&quot;:30}" />
          </div>
          <div v-if="!form.id" style="grid-column: 1 / -1;">
            <label>模型名称</label>
            <p v-if="form.adapter === 'litellm'" class="muted tiny">对外模型名给客户和价目。上游模型填写转换别名，例如 anthropic/claude-sonnet，一家渠道只用同一前缀。</p>
            <p v-else class="muted tiny">上游模型留空则与模型名称相同。保存后写成公共映射，即可调用。</p>
            <div v-for="(row, i) in form.models" :key="i" class="grid2" style="margin-top: 8px;">
              <input v-model="row.id" placeholder="模型名称" />
              <input v-model="row.upstream" placeholder="上游模型，可空" />
            </div>
            <button class="btn link" type="button" @click="form.models.push({ id: '', upstream: '' })">添加一行</button>
          </div>
        </div>
      </form>
      <template #footer="{ requestClose }">
        <button class="btn secondary" type="button" @click="requestClose">取消</button>
        <button class="btn" type="submit" form="channel-import-form" :disabled="saving">保存</button>
      </template>
    </FormModal>

    <DraftDock :drafts="formDrafts" :hidden="anyOpen" @open="resumeDraft" @drop="dropDraft" />
  </section>
</template>

<script setup>
import { computed, onMounted, reactive, ref, watch } from 'vue'
import { onBeforeRouteLeave, useRoute, useRouter } from 'vue-router'
import RouteObserve from './RouteObserve.vue'
import { api } from '../api'
import { hasCap, isTenantScope } from '../auth'
import Can from '../components/Can.vue'
import SearchSelect from '../components/SearchSelect.vue'
import VendorMark from '../components/VendorMark.vue'
import DataTable from '../components/DataTable.vue'
import FormModal from '../components/FormModal.vue'
import DraftDock from '../components/DraftDock.vue'
import { usePagedList } from '../composables/usePagedList'
import { useConfirm } from '../composables/useConfirm'
import { useToast } from '../composables/useToast'
import { splitDraftSlot, useDraftSession, useLeaveGuard } from '../composables/formDraft'
import { FormError, isInputProblem } from '../form-error'

const route = useRoute()
const router = useRouter()
const canObserve = computed(() => hasCap('channel.health.read'))
const panel = ref('list')
watch(() => route.query.panel, (value) => {
  if (!canObserve.value) {
    panel.value = 'list'
    return
  }
  if (value === 'observe') panel.value = 'observe'
}, { immediate: true })
const { ask: askConfirm } = useConfirm()
const toast = useToast()

// server-paged; q searches name, provider and base URL
const list = usePagedList((params) => api.listChannels(params))
const providers = ref([])
const routes = ref([])
const routesReady = ref(false)
const sessionDraft = useDraftSession('channels')
const formDrafts = sessionDraft.book.drafts
const formResumed = sessionDraft.resumed
const leave = useLeaveGuard()
const providerModal = ref(null)
const channelModal = ref(null)
const channelDetail = ref(null)
const error = ref('')
const editing = ref(false)
const saving = ref(false)
const canWrite = computed(() => hasCap('channel.write'))
const litellm = reactive({ base_url: '', configured: false, timeout_ms: 0 })
const columns = computed(() => [
  { key: 'name', title: '渠道', sortable: true },
  { key: 'access', title: '接入方式' },
  { key: 'base_url', title: 'Base URL', optional: true },
  { key: 'probe', title: '探活', optional: true },
  { key: 'status', title: '状态', sortable: true },
  { key: 'health', title: '健康' },
  ...(canWrite.value ? [{ key: 'actions', title: '操作' }] : []),
])
const form = reactive(emptyForm())
const portal = computed(() => isTenantScope())
const extraKeys = ref([])
const extraKey = ref('')
const extraSaving = ref(false)
const provider = ref(null)
const selectedCode = ref('')
const testing = ref(false)
const testResult = ref('')
const modelRows = ref([{ id: '', upstream: '' }])
const providerForm = reactive({ name: '', credential: '', status: 'enabled', channelId: null })
const providerOptions = computed(() => providers.value.map((p) => ({
  value: p.code,
  label: p.name,
  hint: p.channel ? statusLabel(p.channel.status) : '未接入',
  vendor: p.code,
  search: `${p.code} ${p.name} ${p.site || ''}`,
})))

const sameHostText = computed(() => (provider.value?.same_host_channels || []).map((c) => c.name).join('、'))
const anyOpen = computed(() => !!(channelDetail.value || provider.value || editing.value))

function channelPayload() {
  return {
    id: form.id,
    name: form.name,
    base_url: form.base_url,
    credential: form.credential,
    status: form.status,
    extra_headers_text: form.extra_headers_text,
    health_path: form.health_path,
    timeout_ms: form.timeout_ms,
    adapter: form.adapter,
    breaker_text: form.breaker_text,
    models: (form.models || []).map((row) => ({ id: row.id, upstream: row.upstream })),
    extraKey: extraKey.value,
  }
}

function providerPayload() {
  return {
    code: provider.value?.code || '',
    name: providerForm.name,
    credential: providerForm.credential,
    status: providerForm.status,
    channelId: providerForm.channelId,
    models: modelRows.value.map((row) => ({ id: row.id, upstream: row.upstream })),
  }
}

const channelDirty = computed(() => editing.value && sessionDraft.dirty(channelPayload()))
const providerDirty = computed(() => !!provider.value && canWrite.value && sessionDraft.dirty(providerPayload()))

function channelSlot() {
  return form.id ? `channel:${form.id}` : 'channel:new'
}

function providerSlot() {
  return `provider:${provider.value?.code || selectedCode.value || ''}`
}

function requestLeave(action) {
  if (provider.value && providerDirty.value) {
    leave.requestLeave(true, () => providerModal.value?.requestClose(), action)
    return
  }
  if (editing.value && channelDirty.value) {
    leave.requestLeave(true, () => channelModal.value?.requestClose(), action)
    return
  }
  action()
}

onBeforeRouteLeave((to) => {
  if (!(providerDirty.value || channelDirty.value)) return true
  requestLeave(() => router.push(to.fullPath))
  return false
})

function onChannelClose(reason) {
  if (reason === 'discard') sessionDraft.abandon(channelSlot())
  editing.value = false
  leave.finish()
}

function onChannelDraft() {
  const ok = sessionDraft.keep(channelSlot(), {
    title: form.id ? '编辑渠道' : '导入渠道',
    hint: form.name || '未命名',
    payload: channelPayload(),
  })
  if (!ok) {
    toast.error('草稿没有保存下来，请稍后再试')
    leave.stay()
    return
  }
  editing.value = false
  leave.finish()
}

function onProviderClose(reason) {
  if (reason === 'discard') sessionDraft.abandon(providerSlot())
  clearProvider()
  leave.finish()
}

function onProviderDraft() {
  const ok = sessionDraft.keep(providerSlot(), {
    title: '接入渠道',
    hint: providerForm.name || provider.value?.name || '',
    payload: providerPayload(),
  })
  if (!ok) {
    toast.error('草稿没有保存下来，请稍后再试')
    leave.stay()
    return
  }
  clearProvider()
  leave.finish()
}

function dropDraft(entry) {
  sessionDraft.book.drop(entry.slot)
}

function resumeDraft(entry) {
  requestLeave(() => applyDraft(entry))
}

function applyDraft(entry) {
  const payload = entry?.payload || {}
  const { kind, id } = splitDraftSlot(entry.slot)
  channelDetail.value = null
  if (kind === 'provider') {
    const found = providers.value.find((row) => row.code === (payload.code || id))
    if (!found) {
      toast.error('这条草稿对应的厂商已经不在列表里')
      sessionDraft.book.drop(entry.slot)
      return
    }
    editing.value = false
    selectedCode.value = found.code
    applyProvider(found)
    providerForm.name = payload.name || providerForm.name
    providerForm.status = payload.status || providerForm.status
    if (Array.isArray(payload.models) && payload.models.length) {
      modelRows.value = payload.models.map((row) => ({ id: row.id || '', upstream: row.upstream || '' }))
    }
    providerForm.credential = ''
    sessionDraft.arm(providerPayload(), true)
    return
  }
  if (kind === 'channel') {
    clearProvider()
    resetForm({
      ...payload,
      id: payload.id || null,
      credential: '',
      models: Array.isArray(payload.models) && payload.models.length ? payload.models : [{ id: '', upstream: '' }],
    })
    extraKey.value = ''
    sessionDraft.arm(channelPayload(), true)
    editing.value = true
  }
}

function emptyForm() {
  return {
    id: null,
    name: '',
    base_url: '',
    credential: '',
    status: 'enabled',
    extra_headers_text: '',
    health_path: '/healthz',
    timeout_ms: 0,
    adapter: '',
    breaker_text: '',
    models: [{ id: '', upstream: '' }],
  }
}

function resetForm(src) {
  Object.assign(form, emptyForm(), src || {})
}

function accessText(item) {
  if (item.adapter === 'litellm') return '内部协议转换'
  if (item.adapter === 'volc_visual') return '即梦视觉'
  return '直连'
}

function probeLabel(item) {
  if (item.adapter === 'litellm' || item.provider_code) return item.health_path || `${String(item.base_url || '').replace(/\/$/, '')}/models`
  return item.health_path || '/'
}

function onAdapter() {
  if (form.adapter === 'litellm') {
    form.base_url = litellm.base_url
    return
  }
  if (litellm.base_url && form.base_url === litellm.base_url) form.base_url = ''
}

function healthText(item) {
  const h = item.health || {}
  if (item.status === 'disabled') return '已停用'
  if (item.status === 'offline') return '已下架'
  if (h.breaker === 'open') return '熔断中'
  if (h.breaker === 'half') return '半开'
  if (h.status === 'healthy') return '健康'
  if (h.status === 'unhealthy') return '不健康'
  return '未探活'
}

function healthTitle(item) {
  const h = item.health || {}
  const parts = [healthText(item)]
  if (h.last_probe_at) parts.push('最近 ' + h.last_probe_at)
  if (h.last_error) parts.push(h.last_error)
  return parts.join(' · ')
}

function statusLabel(status) {
  if (status === 'enabled') return '启用'
  if (status === 'offline') return '下架'
  return '停用'
}

function statusClass(status) {
  if (status === 'enabled') return 'on'
  if (status === 'offline') return 'warn'
  return 'off'
}

// reload the channel table (current page) and what the provider form needs
async function load() {
  await Promise.all([list.reload(), loadAux()])
}

async function loadAux() {
  error.value = ''
  try {
    const data = await api.listChannelProviders()
    providers.value = data.items || []
    litellm.base_url = data.litellm?.base_url || ''
    litellm.configured = !!data.litellm?.configured
    litellm.timeout_ms = Number(data.litellm?.timeout_ms || 0)
  } catch {
    providers.value = []
    litellm.base_url = ''
    litellm.configured = false
    litellm.timeout_ms = 0
  }
  if (!hasCap('route.read')) {
    routes.value = []
    routesReady.value = false
    return
  }
  try {
    routes.value = (await api.listRoutes()).items || []
    routesReady.value = true
  } catch {
    routes.value = []
    routesReady.value = false
  }
}

function clearProvider() {
  selectedCode.value = ''
  provider.value = null
  testResult.value = ''
}

function openChannelDetail(item) {
  requestLeave(() => {
    editing.value = false
    clearProvider()
    channelDetail.value = item
  })
}

function presentChannel(fromDraft) {
  sessionDraft.arm(channelPayload(), fromDraft)
  editing.value = true
}

function startCreate() {
  requestLeave(() => {
    clearProvider()
    channelDetail.value = null
    resetForm()
    extraKey.value = ''
    extraKeys.value = []
    presentChannel(false)
  })
}

function startEdit(item) {
  requestLeave(() => {
    channelDetail.value = null
    if (item.provider_code) {
      const p = providers.value.find((row) => row.code === item.provider_code)
      if (p) {
        editing.value = false
        selectedCode.value = p.code
        applyProvider(p)
        sessionDraft.arm(providerPayload(), false)
        return
      }
    }
    clearProvider()
    resetForm({
      id: item.id,
      name: item.name,
      base_url: item.base_url,
      credential: '',
      status: item.status,
      extra_headers_text: item.extra_headers && Object.keys(item.extra_headers).length
        ? JSON.stringify(item.extra_headers)
        : '',
      health_path: item.health_path || '',
      timeout_ms: item.timeout_ms || 0,
      adapter: item.adapter || '',
      breaker_text: item.breaker_policy ? JSON.stringify(item.breaker_policy) : '',
    })
    extraKey.value = ''
    extraKeys.value = []
    presentChannel(false)
    if (!portal.value && hasCap('channel.read')) {
      api.listChannelCredentials(item.id).then((data) => { extraKeys.value = data.items || [] }).catch(() => { extraKeys.value = [] })
    }
  })
}

function fillModels(p) {
  const mine = p.channel
    ? routes.value.filter((r) => Number(r.channel_id) === Number(p.channel.id) && !r.tenant_id && r.status === 'enabled')
    : []
  modelRows.value = mine.map((r) => ({
    id: r.public_model,
    upstream: p.protocol === 'litellm' ? r.upstream_model : (r.upstream_model === r.public_model ? '' : r.upstream_model),
  }))
  if (!modelRows.value.length) modelRows.value = [{ id: '', upstream: '' }]
}

function applyProvider(p) {
  provider.value = p
  testResult.value = ''
  if (p.channel) {
    const ch = list.items.find((item) => item.id === p.channel.id) || p.channel
    providerForm.name = ch.name
    providerForm.credential = ''
    providerForm.status = ch.status || 'enabled'
    providerForm.channelId = p.channel.id
  } else {
    providerForm.name = p.name
    providerForm.credential = ''
    providerForm.status = 'enabled'
    providerForm.channelId = null
  }
  fillModels(p)
}

function openProviderCode(code) {
  channelDetail.value = null
  editing.value = false
  error.value = ''
  const p = providers.value.find((row) => row.code === code)
  if (!p) {
    clearProvider()
    return
  }
  selectedCode.value = code
  applyProvider(p)
  sessionDraft.arm(providerPayload(), false)
}

function onPickProvider() {
  const code = selectedCode.value
  const prev = provider.value?.code || ''
  if (code === prev && provider.value) return
  const blocked = (provider.value && providerDirty.value) || (editing.value && channelDirty.value)
  if (blocked) selectedCode.value = prev
  requestLeave(() => openProviderCode(code))
}

async function testProvider() {
  testResult.value = ''
  if (!providerForm.credential.trim()) {
    testResult.value = '请先填写密钥再测试。失败不阻止保存。'
    return
  }
  testing.value = true
  try {
    const res = await api.testChannelProvider({
      provider_code: provider.value.code,
      credential: providerForm.credential,
    })
    testResult.value = res.ok ? '连接成功。' : `连接失败：${res.error || '未知错误'}。仍可保存，探活会继续跑。`
  } catch (e) {
    testResult.value = e.message
  } finally {
    testing.value = false
  }
}

function selectedModels() {
  const protocol = provider.value?.protocol === 'litellm'
  return modelRows.value
    .map((r) => ({ id: String(r.id || '').trim(), upstream: String(r.upstream || '').trim() }))
    .filter((r) => r.id || r.upstream)
    .map((r) => ({ id: r.id, upstream: r.upstream || (protocol ? '' : r.id) }))
}

function resultNote(res, created) {
  const parts = [created ? '已接入，可通过映射调用。' : '已保存']
  for (const row of res?.shared_models || []) {
    parts.push(`${row.public_model} 已由 ${row.channels.join('、')} 承载，按权重分流，权重到映射页调整。`)
  }
  for (const line of res?.route_notices || []) parts.push(line)
  return parts.join(' ')
}

async function saveProvider() {
  saving.value = true
  error.value = ''
  const created = !providerForm.channelId
  const code = provider.value.code
  try {
    const models = selectedModels()
    if (models.some((m) => !m.id)) throw new FormError('请填写模型名称')
    if (created && !models.length) throw new FormError('请填写模型名称')
    if (provider.value?.protocol === 'litellm') {
      if (!provider.value.configured) throw new FormError('内部协议转换未配置，请先设置 LITELLM_BASE_URL')
      if (models.some((m) => !m.upstream)) throw new FormError('请填写转换别名，格式为厂商前缀/模型名')
    }
    let res
    if (providerForm.channelId) {
      const payload = {
        name: providerForm.name,
        credential: providerForm.credential,
        status: providerForm.status,
      }
      if (routesReady.value) payload.models = models
      res = await api.updateChannel(providerForm.channelId, payload)
    } else {
      res = await api.connectChannel({
        provider_code: code,
        name: providerForm.name,
        credential: providerForm.credential,
        models,
      })
    }
    await load()
    sessionDraft.settle(`provider:${code}`)
    selectedCode.value = code
    const p = providers.value.find((row) => row.code === code)
    if (p) {
      applyProvider(p)
      sessionDraft.arm(providerPayload(), false)
    }
    toast.success(resultNote(res, created))
  } catch (e) {
    if (isInputProblem(e)) error.value = e.message
    else toast.error(e)
  } finally {
    saving.value = false
  }
}

function parseHeaders(text) {
  const t = (text || '').trim()
  if (!t) return {}
  const obj = JSON.parse(t)
  if (typeof obj !== 'object' || Array.isArray(obj) || obj == null) {
    throw new FormError('额外请求头必须是 JSON 对象')
  }
  return obj
}

function parseBreaker(text) {
  const t = (text || '').trim()
  if (!t) return null
  const obj = JSON.parse(t)
  if (typeof obj !== 'object' || Array.isArray(obj) || obj == null) {
    throw new FormError('熔断策略必须是 JSON 对象')
  }
  return obj
}

async function addExtraKey() {
  const secret = extraKey.value.trim()
  if (!form.id || !secret) return
  extraSaving.value = true
  error.value = ''
  try {
    const saved = await api.createChannelCredential(form.id, { credential: secret })
    extraKey.value = ''
    extraKeys.value = [...extraKeys.value.filter((row) => row.slot !== saved.slot), saved].sort((a, b) => a.slot - b.slot)
    toast.success('附加密钥已保存，页面只保留掩码')
  } catch (e) {
    if (isInputProblem(e)) error.value = e.message
    else toast.error(e)
  } finally {
    extraSaving.value = false
  }
}

async function removeExtraKey(row) {
  if (!form.id) return
  try {
    await api.deleteChannelCredential(form.id, row.slot)
    extraKeys.value = extraKeys.value.filter((item) => item.slot !== row.slot)
    toast.success('已删除附加密钥，主密钥未改')
  } catch (e) {
    toast.error(e)
  }
}

async function save() {
  saving.value = true
  error.value = ''
  try {
    if (form.adapter === 'litellm') {
      if (!litellm.configured) throw new FormError('内部协议转换未配置，请先设置 LITELLM_BASE_URL')
      const timeout = Number(form.timeout_ms) || 0
      if (timeout <= 0) throw new FormError('协议转换渠道必须填写转发超时')
      if (litellm.timeout_ms > 0 && timeout <= litellm.timeout_ms) throw new FormError('转发超时必须大于内部协议转换访问厂商的超时')
    }
    const body = {
      name: form.name,
      base_url: form.base_url,
      credential: form.credential,
      status: form.status,
      extra_headers: parseHeaders(form.extra_headers_text),
      health_path: form.health_path,
      timeout_ms: Number(form.timeout_ms) || 0,
      adapter: form.adapter || '',
      breaker_policy: parseBreaker(form.breaker_text),
    }
    if (form.id) {
      await api.updateChannel(form.id, body)
      toast.success('已保存')
    } else {
      const models = (form.models || [])
        .map((r) => ({ id: String(r.id || '').trim(), upstream: String(r.upstream || '').trim() }))
        .filter((r) => r.id || r.upstream)
      if (!models.length || models.some((m) => !m.id)) throw new FormError('请填写模型名称')
      if (form.adapter === 'litellm') {
        if (models.some((m) => !m.upstream)) throw new FormError('请填写转换别名，格式为厂商前缀/模型名')
      } else {
        for (const m of models) if (!m.upstream) m.upstream = m.id
      }
      const created = await api.createChannel(body)
      const made = []
      try {
        for (const m of models) {
          const route = await api.createRoute({
            public_model: m.id,
            upstream_model: m.upstream,
            channel_id: created.id,
            status: 'enabled',
            weight: 1,
            tenant_id: null,
            modality: form.adapter === 'volc_visual' ? 'image' : 'chat',
          })
          made.push(route.id)
        }
      } catch (err) {
        for (const id of made) {
          try { await api.deleteRoute(id) } catch { /* 回滚时忽略单条失败 */ }
        }
        try { await api.deleteChannel(created.id) } catch { /* 渠道已无映射时再删 */ }
        throw err
      }
      toast.success('已导入，可通过映射调用。')
    }
    sessionDraft.settle(channelSlot())
    editing.value = false
    await load()
  } catch (e) {
    if (isInputProblem(e)) error.value = e.message
    else toast.error(e)
  } finally {
    saving.value = false
  }
}

async function removeProvider(p) {
  error.value = ''
  let mine = []
  try {
    const data = await api.listRoutes()
    const all = data.items || []
    mine = all.filter((r) => Number(r.channel_id) === Number(p.channel.id))
    const vanish = []
    for (const r of mine) {
      if (r.status !== 'enabled') continue
      const other = all.some((x) => x.public_model === r.public_model && x.status === 'enabled' && Number(x.channel_id) !== Number(p.channel.id))
      if (!other && !vanish.includes(r.public_model)) vanish.push(r.public_model)
    }
    const impact = [`将删除渠道及其 ${mine.length} 条映射，不能撤销`]
    if (vanish.length) impact.push(`以下对外模型将从模型广场消失：${vanish.join('、')}`)
    const ok = await askConfirm({
      level: 'danger',
      title: '移除渠道',
      message: `移除渠道「${p.channel.name}」。`,
      impact,
      expect: String(p.channel.name),
      confirmText: '确认移除',
    })
    if (!ok) return
    for (const r of mine) await api.deleteRoute(r.id)
    await api.deleteChannel(p.channel.id)
    toast.success('已移除')
    const code = p.code || selectedCode.value
    await load()
    selectedCode.value = code
    const next = providers.value.find((row) => row.code === code)
    if (next) applyProvider(next)
    else clearProvider()
  } catch (e) {
    toast.error(e)
  }
}

async function remove(item) {
  if (item.provider_code) {
    const p = providers.value.find((row) => row.code === item.provider_code) || {
      channel: { id: item.id, name: item.name, status: item.status },
    }
    await removeProvider(p)
    return
  }
  const ok = await askConfirm({
    level: 'danger',
    title: '删除渠道',
    message: `删除渠道「${item.name}」。`,
    impact: ['删除后不能撤销，需要时只能重新接入'],
    expect: String(item.name),
    confirmText: '确认删除',
  })
  if (!ok) return
  error.value = ''
  try {
    await api.deleteChannel(item.id)
    toast.success('已删除')
    await load()
  } catch (e) {
    toast.error(e)
  }
}

onMounted(() => load())
</script>
