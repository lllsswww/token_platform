<template>
  <section class="card">
    <div v-if="error && !anyOpen" class="alert err">{{ error }}</div>

    <div class="toolbar">
      <Can cap="route.write">
        <button class="btn" type="button" @click="startCreate">新建映射</button>
      </Can>
      <input
        v-model="search"
        type="search"
        class="dt-search-input"
        data-routes-search
        placeholder="搜索对外模型、上游模型或渠道"
        aria-label="搜索映射"
      />
    </div>

    <FormModal
      ref="routeModal"
      :open="editing"
      :title="form.id ? '编辑映射' : (attachTo ? '添加渠道' : '新建映射')"
      subtitle="同一对外模型可以挂多条渠道。权重只参与加权轮询。租户留空是公共池。"
      label="映射"
      wide
      :dirty="routeDirty"
      :resumed="formResumed"
      @close="onRouteClose"
      @draft="onRouteDraft"
      @stay="leave.stay"
    >
      <div v-if="error" class="alert err">{{ error }}</div>
      <form id="route-form" @submit.prevent="save">
        <div class="hint-row">同一对外模型可以挂多条渠道。权重只参与加权轮询。租户留空是公共池，填写后仅该租户能走到这条渠道。成本系数只给成本选路用。客户定价按对外模型一份；上游成本按这条渠道记，可空。渠道「下架」会使该模型在校验闸返回 MODEL_OFFLINE。状态为启用且渠道在线的对外模型，会同时出现在模型广场。</div>
        <div class="kind-switch wrap" role="tablist" aria-label="能力">
          <button
            v-for="item in modalityChoices"
            :key="item.value"
            type="button"
            role="tab"
            :class="{ 'is-on': form.modality === item.value }"
            :aria-selected="form.modality === item.value"
            :disabled="shapeLocked"
            @click="pickModality(item.value)"
          >
            {{ item.label }}
          </button>
        </div>
        <p class="muted tiny">{{ activeModality.hint }}</p>
        <p v-if="shapeLocked" class="muted tiny">这个对外模型已有映射，能力与定价沿用已有设置。这里只填这一条渠道的上游成本。</p>

        <div class="grid2">
          <div>
            <label>对外模型名 public_model</label>
            <input v-model="form.public_model" required placeholder="demo-model" :disabled="!!form.id || !!attachTo" />
          </div>
          <div>
            <label>上游模型名 upstream_model</label>
            <input v-model="form.upstream_model" required :placeholder="litellmChannel ? 'anthropic/claude-sonnet' : '可与对外名不同'" />
            <p v-if="upstreamHint" class="muted tiny">{{ upstreamHint }}</p>
            <div v-if="templateIDs.length || jimengChannel" class="chip-row">
              <button v-for="id in templateIDs" :key="id" class="chip" type="button" @click="form.upstream_model = id">{{ id }}</button>
              <button v-if="jimengChannel" class="chip" type="button" @click="useJimeng">jimeng_t2i_v40</button>
            </div>
          </div>
          <div>
            <label>渠道</label>
            <SearchSelect v-model="form.channel_id" :options="channelSelectOptions" required number placeholder="请选择" search-placeholder="搜索渠道" />
          </div>
          <div>
            <label>权重</label>
            <input v-model.number="form.weight" type="number" min="1" max="1000" required />
          </div>
          <div>
            <label>优先级</label>
            <input v-model="form.priority" type="number" step="1" placeholder="0" />
            <p class="muted tiny">只有尝试次数大于 1 时，数值越大越先试；与限流策略的优先级不是同一字段</p>
          </div>
          <div>
            <label>状态</label>
            <select v-model="form.status">
              <option value="enabled">启用</option>
              <option value="disabled">停用</option>
            </select>
          </div>
          <div>
            <label>租户 tenant_id</label>
            <input v-model="form.tenant_id" type="number" min="1" placeholder="空 = 公共池" />
          </div>
          <div>
            <label>成本系数 cost_coef</label>
            <input v-model="form.cost_coef" type="number" min="0" step="any" placeholder="空 = 不参与成本选路" />
          </div>
        </div>

        <h2 class="section-label">客户定价</h2>
        <p class="muted tiny">{{ listHint }}</p>
        <p v-if="shapeLocked || !canPublish" class="muted tiny">{{ listSummary }}</p>
        <template v-else>
          <div class="grid2">
            <template v-if="isMedia(form.modality)">
              <div>
                <label>{{ activeModality.listLabel }}</label>
                <input v-model="form.list_unit" type="number" min="0" step="any" :placeholder="activeModality.listPlaceholder" />
              </div>
            </template>
            <template v-else>
              <div>
                <label>输入价（元 / 百万 tokens）</label>
                <input v-model="form.list_input" type="number" min="0" step="any" placeholder="未命中缓存的输入" />
              </div>
              <div v-if="form.modality === 'chat'">
                <label>缓存命中输入价（元 / 百万 tokens）</label>
                <input v-model="form.list_cache" type="number" min="0" step="any" placeholder="留空则与输入价相同" />
              </div>
              <div v-if="form.modality !== 'embedding'">
                <label>输出价（元 / 百万 tokens）</label>
                <input v-model="form.list_output" type="number" min="0" step="any" placeholder="生成的输出" />
              </div>
            </template>
          </div>
          <template v-if="form.modality === 'chat'">
            <button class="btn link" type="button" style="margin-top: 8px;" @click="showMore = !showMore">{{ showMore ? '收起更多计费项' : '更多计费项' }}</button>
            <div v-if="showMore" class="grid2" style="margin-top: 10px;">
              <div>
                <label>缓存写入价（元 / 百万 tokens）</label>
                <input v-model="form.list_cache_write" type="number" min="0" step="any" placeholder="留空则与输入价相同" />
              </div>
              <div>
                <label>推理价（元 / 百万 tokens）</label>
                <input v-model="form.list_reasoning" type="number" min="0" step="any" placeholder="留空则与输出价相同" />
              </div>
              <div>
                <label>工具调用价（元 / 次）</label>
                <input v-model="form.list_tool" type="number" min="0" step="any" placeholder="留空则不计" />
              </div>
            </div>
          </template>
        </template>

        <h2 class="section-label">上游成本</h2>
        <p class="muted tiny">{{ activeModality.costHint }}</p>
        <div class="grid2">
          <template v-if="isMedia(form.modality)">
            <div>
              <label>{{ activeModality.costLabel }}</label>
              <input v-model="form.cost_unit_price" type="number" min="0" step="any" placeholder="空 = 这条映射不计上游成本" />
            </div>
          </template>
          <template v-else>
            <div>
              <label>上游输入单价（元 / 百万 tokens）</label>
              <input v-model="form.cost_input_price" type="number" min="0" step="any" placeholder="空 = 这条映射不计上游成本" />
            </div>
            <div v-if="form.modality !== 'embedding'">
              <label>上游输出单价（元 / 百万 tokens）</label>
              <input v-model="form.cost_output_price" type="number" min="0" step="any" placeholder="空 = 输出不计成本" />
            </div>
          </template>
        </div>
      </form>
      <template #footer="{ requestClose }">
        <button class="btn secondary" type="button" @click="requestClose">取消</button>
        <button class="btn" type="submit" form="route-form" :disabled="saving">保存</button>
      </template>
    </FormModal>

    <div v-if="groups.length === 0 && !editing" class="muted" data-routes-empty>
      {{ search.trim() ? '没有符合搜索条件的映射。' : '还没有映射。先建渠道，再把对外模型勾到一条或多条渠道上。' }}
    </div>

    <article v-for="group in groups" :key="group.model" class="model-card">
      <header class="model-card-head">
        <div>
          <div class="mono model-title">{{ group.model }}</div>
          <div class="muted">{{ modalityLabel(groupModality(group)) }} · {{ groupListText(group) }} · {{ group.rows.length }} 条渠道 · 流量份额按公共池加本租户计算</div>
        </div>
        <Can cap="route.write">
          <button class="btn secondary btn-sm" type="button" @click="startAdd(group.model)">添加渠道</button>
        </Can>
      </header>
      <table>
        <thead>
          <tr>
            <th>渠道</th>
            <th>上游模型</th>
            <th>能力</th>
            <th>权重</th>
            <th>优先级</th>
            <th>流量份额</th>
            <th>租户</th>
            <th>成本系数</th>
            <th>上游单价</th>
            <th>状态</th>
            <th>操作</th>
          </tr>
        </thead>
        <tbody>
          <tr v-for="item in group.rows" :key="item.id">
            <td>
              <span class="name-with-dot">
                <span class="dot" :class="channelDot(item)"></span>
                <button class="link-name" type="button" @click="openRouteDetail(item)">{{ item.channel_name }}</button>
              </span>
              <div v-if="accessLabel(item)" class="muted tiny">{{ accessLabel(item) }}</div>
            </td>
            <td class="mono">{{ item.upstream_model }}</td>
            <td>{{ modalityLabel(item.modality) }}</td>
            <td>
              <div v-if="canWeight" class="weight-ctl">
                <button class="btn secondary btn-sm" type="button" :disabled="item.weight <= 1" @click="nudge(item, -1)">−</button>
                <input
                  class="weight-input"
                  type="number"
                  min="1"
                  max="1000"
                  :value="item.weight"
                  @change="onWeightInput(item, $event)"
                />
                <button class="btn secondary btn-sm" type="button" :disabled="item.weight >= 1000" @click="nudge(item, 1)">+</button>
              </div>
              <span v-else class="mono">{{ item.weight }}</span>
            </td>
            <td class="mono">{{ item.priority || 0 }}</td>
            <td>
              <div class="share">
                <div class="meter"><span :style="{ width: sharePct(item, group) + '%' }"></span></div>
                <span class="muted">{{ sharePct(item, group) }}%</span>
              </div>
            </td>
            <td>{{ tenantText(item) }}</td>
            <td class="mono">{{ item.cost_coef == null ? '—' : item.cost_coef }}</td>
            <td class="mono tiny">{{ upstreamPriceText(item) }}</td>
            <td><span class="badge" :class="item.status === 'enabled' ? 'on' : 'off'">{{ item.status === 'enabled' ? '启用' : '停用' }}</span></td>
            <td>
              <button class="btn link" type="button" @click="openRouteDetail(item)">详情</button>
              <template v-if="canWrite">
                <button class="btn link" type="button" @click="startEdit(item)">编辑</button>
                <button class="btn link" type="button" @click="remove(item)">删除</button>
              </template>
            </td>
          </tr>
        </tbody>
      </table>
    </article>

    <article v-if="!portal" class="model-card">
      <header class="model-card-head">
        <div>
          <div class="model-title">收紧策略</div>
          <div class="muted">只能把尝试次数、粘滞和缓存再收紧。停用的行不会进入快照。租户会话看不到这里。</div>
        </div>
        <Can cap="route.write">
          <button class="btn secondary btn-sm" type="button" @click="startPolicy">新建策略</button>
        </Can>
      </header>
      <FormModal
        ref="policyModal"
        :open="policyEditing"
        :title="policy.id ? '编辑策略' : '新建策略'"
        subtitle="只能把尝试次数、粘滞和缓存再收紧。停用的行不会进入快照。"
        label="收紧策略"
        wide
        :dirty="policyDirty"
        :resumed="formResumed"
        @close="onPolicyClose"
        @draft="onPolicyDraft"
        @stay="leave.stay"
      >
        <div v-if="error" class="alert err">{{ error }}</div>
        <form id="route-policy-form" @submit.prevent="savePolicy">
          <div class="grid2">
            <div>
              <label>范围</label>
              <select v-model="policy.scope">
                <option value="model">模型</option>
                <option value="tenant">租户</option>
                <option value="tenant_model">租户 + 模型</option>
              </select>
            </div>
            <div>
              <label>状态</label>
              <select v-model="policy.status">
                <option value="enabled">启用</option>
                <option value="disabled">停用</option>
              </select>
            </div>
            <div v-if="policy.scope !== 'model'">
              <label>租户</label>
              <input v-model="policy.tenant_id" type="number" min="1" required />
            </div>
            <div v-if="policy.scope !== 'tenant'">
              <label>对外模型</label>
              <input v-model="policy.public_model" required />
            </div>
            <div>
              <label>尝试次数（空 = 沿用进程）</label>
              <input v-model="policy.failover_attempts" type="number" min="1" max="3" placeholder="沿用" />
            </div>
            <div>
              <label>粘滞</label>
              <select v-model="policy.sticky">
                <option value="">沿用</option>
                <option value="off">关闭</option>
              </select>
            </div>
            <div>
              <label>缓存</label>
              <select v-model="policy.cache">
                <option value="">沿用</option>
                <option value="off">关闭</option>
              </select>
            </div>
          </div>
        </form>
        <template #footer="{ requestClose }">
          <button class="btn secondary" type="button" @click="requestClose">取消</button>
          <button class="btn" type="submit" form="route-policy-form" :disabled="policySaving">保存</button>
        </template>
      </FormModal>
      <table v-if="policies.length">
        <thead>
          <tr><th>范围</th><th>租户</th><th>模型</th><th>尝试</th><th>粘滞</th><th>缓存</th><th>状态</th><th v-if="canWrite">操作</th></tr>
        </thead>
        <tbody>
          <tr v-for="row in policies" :key="row.id">
            <td>{{ row.scope }}</td>
            <td>{{ row.tenant_id || '—' }}</td>
            <td class="mono">{{ row.public_model || '—' }}</td>
            <td>{{ row.failover_attempts ?? '沿用' }}</td>
            <td>{{ row.sticky || '沿用' }}</td>
            <td>{{ row.cache || '沿用' }}</td>
            <td>{{ row.status === 'enabled' ? '启用' : '停用' }}</td>
            <td v-if="canWrite">
              <button class="btn link" type="button" @click="editPolicy(row)">编辑</button>
              <button class="btn link" type="button" @click="removePolicy(row)">删除</button>
            </td>
          </tr>
        </tbody>
      </table>
      <p v-else class="muted">还没有收紧策略。不填时全平台沿用进程配置。</p>
    </article>

    <FormModal
      :open="!!routeDetail"
      :title="routeDetail ? routeDetail.public_model : '映射'"
      :subtitle="routeDetail ? routeDetail.channel_name : ''"
      label="映射详情"
      :guard="false"
      wide
      @close="routeDetail = null"
    >
      <dl v-if="routeDetail" class="prov-dl">
        <dt>对外模型</dt><dd class="mono">{{ routeDetail.public_model }}</dd>
        <dt>上游模型</dt><dd class="mono">{{ routeDetail.upstream_model }}</dd>
        <dt>渠道</dt><dd>{{ routeDetail.channel_name }}</dd>
        <dt>能力</dt><dd>{{ modalityLabel(routeDetail.modality) }}</dd>
        <dt>权重</dt><dd>{{ routeDetail.weight || 1 }}</dd>
        <dt>优先级</dt><dd>{{ routeDetail.priority || 0 }}</dd>
        <dt>租户</dt><dd>{{ tenantText(routeDetail) }}</dd>
        <dt>成本系数</dt><dd class="mono">{{ routeDetail.cost_coef == null ? '—' : routeDetail.cost_coef }}</dd>
        <dt>上游单价</dt><dd class="mono">{{ upstreamPriceText(routeDetail) }}</dd>
        <dt>状态</dt><dd>{{ routeDetail.status === 'enabled' ? '启用' : '停用' }}</dd>
      </dl>
      <template v-if="routeDetail && canWrite" #footer>
        <button class="btn" type="button" @click="startEdit(routeDetail)">编辑</button>
      </template>
    </FormModal>

    <DraftDock :drafts="formDrafts" :hidden="anyOpen" @open="resumeDraft" @drop="dropDraft" />
  </section>
</template>

<script setup>
import { computed, nextTick, onMounted, reactive, ref, watch } from 'vue'
import { onBeforeRouteLeave, useRouter } from 'vue-router'
import { api } from '../api'
import { hasCap, isTenantScope } from '../auth'
import Can from '../components/Can.vue'
import SearchSelect from '../components/SearchSelect.vue'
import FormModal from '../components/FormModal.vue'
import DraftDock from '../components/DraftDock.vue'
import { channelOptions } from '../select-options'
import { billUnitLabel } from '../bill-unit'
import { fromMillionPrice, meterListed, millionPriceLabel, toMillionPrice } from '../token-price'
import { useConfirm } from '../composables/useConfirm'
import { useToast } from '../composables/useToast'
import { splitDraftSlot, useDraftSession, useLeaveGuard } from '../composables/formDraft'
import { FormError, isInputProblem } from '../form-error'

const router = useRouter()
const { ask: askConfirm } = useConfirm()
const toast = useToast()

const MODALITIES = [
  {
    value: 'chat',
    label: '对话',
    hint: 'POST /v1/chat/completions。未缓存输入、缓存命中输入和输出分开计价。',
    costHint: '上游成本按整段输入 token 和输出 token 入账。缓存命中价只写在客户定价。',
  },
  {
    value: 'completion',
    label: '补全',
    hint: 'POST /v1/completions。按输入和输出 token 计价。',
    costHint: '上游成本按整段输入 token 和输出 token 入账。可空。',
  },
  {
    value: 'embedding',
    label: '向量',
    hint: 'POST /v1/embeddings。只按输入 token 计价。',
    costHint: '上游成本只记输入 token。可空。',
  },
  {
    value: 'image',
    label: '图像',
    hint: 'POST /v1/images/generations。按返回的图片张数计价，参考图不另计。',
    listLabel: '每张输出图像的价格（元 / 张）',
    listPlaceholder: '客户实际扣费',
    costLabel: '上游每张成本（元 / 张）',
    costHint: '只进入成本账单。空着表示这条映射不计上游成本。',
    billUnit: 'image',
  },
  {
    value: 'video',
    label: '视频',
    hint: 'POST /v1/videos。按生成秒数计价。视频厂商适配尚未接入，定价可以先填。',
    listLabel: '每秒输出视频的价格（元 / 秒）',
    listPlaceholder: '客户实际扣费',
    costLabel: '上游每秒成本（元 / 秒）',
    costHint: '只进入成本账单。空着表示这条映射不计上游成本。',
    billUnit: 'video_second',
  },
  {
    value: 'speech',
    label: '语音',
    hint: 'POST /v1/audio/speech。按合成文本的万字符计价。语音厂商适配尚未接入，定价可以先填。',
    listLabel: '每万字符的价格（元 / 万字符）',
    listPlaceholder: '合成文本',
    costLabel: '上游每万字符成本（元 / 万字符）',
    costHint: '只进入成本账单。空着表示这条映射不计上游成本。',
    billUnit: 'chars_10k',
  },
]

const items = ref([])
const channels = ref([])
const providers = ref([])
const tenants = ref([])
const prices = ref([])
const error = ref('')
const editing = ref(false)
const saving = ref(false)
const showMore = ref(false)
const canWrite = computed(() => hasCap('route.write'))
const canWeight = computed(() => hasCap('route.write') || hasCap('route.weight.write'))
const canPublish = computed(() => hasCap('price.publish'))
const canReadPrice = computed(() => hasCap('price.read') || hasCap('price.publish') || hasCap('sku.read'))
const portal = computed(() => isTenantScope())
const policies = ref([])
const policyEditing = ref(false)
const policySaving = ref(false)
const policy = reactive(emptyPolicy())
const form = reactive(emptyForm())
const attachTo = ref('')
const routeDetail = ref(null)
const sessionDraft = useDraftSession('routes')
const formDrafts = sessionDraft.book.drafts
const formResumed = sessionDraft.resumed
const leave = useLeaveGuard()
const routeModal = ref(null)
const policyModal = ref(null)
const anyOpen = computed(() => !!(editing.value || policyEditing.value || routeDetail.value))

function routePayload() {
  return {
    id: form.id,
    origin_modality: form.origin_modality,
    public_model: form.public_model,
    upstream_model: form.upstream_model,
    channel_id: form.channel_id,
    status: form.status,
    weight: form.weight,
    priority: form.priority,
    tenant_id: form.tenant_id,
    cost_coef: form.cost_coef,
    cost_input_price: form.cost_input_price,
    cost_output_price: form.cost_output_price,
    cost_unit_price: form.cost_unit_price,
    modality: form.modality,
    list_input: form.list_input,
    list_output: form.list_output,
    list_cache: form.list_cache,
    list_cache_write: form.list_cache_write,
    list_reasoning: form.list_reasoning,
    list_tool: form.list_tool,
    list_unit: form.list_unit,
    showMore: showMore.value,
    attachTo: attachTo.value,
  }
}

function policyPayload() {
  return {
    id: policy.id,
    scope: policy.scope,
    tenant_id: policy.tenant_id,
    public_model: policy.public_model,
    failover_attempts: policy.failover_attempts,
    sticky: policy.sticky,
    cache: policy.cache,
    status: policy.status,
  }
}

const routeDirty = computed(() => editing.value && sessionDraft.dirty(routePayload()))
const policyDirty = computed(() => policyEditing.value && sessionDraft.dirty(policyPayload()))

function routeSlot() {
  if (form.id) return `route:${form.id}`
  if (attachTo.value) return `route-add:${attachTo.value}`
  return 'route:new'
}

function policySlot() {
  return policy.id ? `policy:${policy.id}` : 'policy:new'
}

function requestLeave(action) {
  if (editing.value && routeDirty.value) {
    leave.requestLeave(true, () => routeModal.value?.requestClose(), action)
    return
  }
  if (policyEditing.value && policyDirty.value) {
    leave.requestLeave(true, () => policyModal.value?.requestClose(), action)
    return
  }
  action()
}

onBeforeRouteLeave((to) => {
  if (!(routeDirty.value || policyDirty.value)) return true
  requestLeave(() => router.push(to.fullPath))
  return false
})

function presentRoute(fromDraft) {
  sessionDraft.arm(routePayload(), fromDraft)
  editing.value = true
  nextTick(() => {
    if (editing.value) sessionDraft.arm(routePayload(), fromDraft)
  })
}

function presentPolicy(fromDraft) {
  sessionDraft.arm(policyPayload(), fromDraft)
  policyEditing.value = true
}

function onRouteClose(reason) {
  if (reason === 'discard') sessionDraft.abandon(routeSlot())
  editing.value = false
  leave.finish()
}

function onRouteDraft() {
  const title = form.id ? '编辑映射' : (attachTo.value ? '添加渠道' : '新建映射')
  const ok = sessionDraft.keep(routeSlot(), {
    title,
    hint: form.public_model || '未命名',
    payload: routePayload(),
  })
  if (!ok) {
    toast.error('草稿没有保存下来，请稍后再试')
    leave.stay()
    return
  }
  editing.value = false
  leave.finish()
}

function onPolicyClose(reason) {
  if (reason === 'discard') sessionDraft.abandon(policySlot())
  policyEditing.value = false
  leave.finish()
}

function onPolicyDraft() {
  const ok = sessionDraft.keep(policySlot(), {
    title: policy.id ? '编辑策略' : '新建策略',
    hint: policy.public_model || policy.scope || '',
    payload: policyPayload(),
  })
  if (!ok) {
    toast.error('草稿没有保存下来，请稍后再试')
    leave.stay()
    return
  }
  policyEditing.value = false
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
  const { kind } = splitDraftSlot(entry.slot)
  routeDetail.value = null
  if (kind === 'route' || kind === 'route-add') {
    policyEditing.value = false
    attachTo.value = payload.attachTo || ''
    showMore.value = !!payload.showMore
    const fields = { ...payload }
    delete fields.showMore
    delete fields.attachTo
    Object.assign(form, emptyForm(), fields)
    presentRoute(true)
    return
  }
  if (kind === 'policy') {
    editing.value = false
    Object.assign(policy, emptyPolicy(), payload)
    presentPolicy(true)
  }
}

function openRouteDetail(item) {
  requestLeave(() => {
    editing.value = false
    policyEditing.value = false
    routeDetail.value = item
  })
}

function emptyForm() {
  return {
    id: null,
    origin_modality: '',
    public_model: '',
    upstream_model: '',
    channel_id: 0,
    status: 'enabled',
    weight: 1,
    priority: '',
    tenant_id: '',
    cost_coef: '',
    cost_input_price: '',
    cost_output_price: '',
    cost_unit_price: '',
    modality: 'chat',
    list_input: '',
    list_output: '',
    list_cache: '',
    list_cache_write: '',
    list_reasoning: '',
    list_tool: '',
    list_unit: '',
  }
}

function modalityMeta(value) {
  return MODALITIES.find((item) => item.value === value) || MODALITIES[0]
}

function modalityLabel(value) {
  return modalityMeta(value || 'chat').label
}

function isMedia(value) {
  return value === 'image' || value === 'video' || value === 'speech'
}

function modalityRank(value) {
  return { image: 50, video: 40, speech: 30, embedding: 20, completion: 10, chat: 0 }[value] || 0
}

const activeModality = computed(() => modalityMeta(form.modality))

const shapeLocked = computed(() => {
  if (form.id) return false
  const name = String(form.public_model || '').trim()
  if (!name) return false
  return items.value.some((row) => row.public_model === name)
})

const listHint = computed(() => {
  if (shapeLocked.value) return '定价属于对外模型，添加渠道时不在这里改。'
  if (!canPublish.value) return '当前账号不能修改定价。映射可以先保存。'
  if (priceFor(String(form.public_model || '').trim())) return '修改后会更新定价。全部清空则保持原定价。'
  return '留空可先保存映射。没有定价时调用返回 PRICE_UNAVAILABLE。'
})

const listSummary = computed(() => {
  const text = groupListText({ model: String(form.public_model || '').trim(), rows: rowsOf(form.public_model) })
  if (!canPublish.value && !shapeLocked.value) return `${text}。当前账号不能修改定价。`
  return text
})

function rowsOf(model) {
  const name = String(model || '').trim()
  return items.value.filter((row) => row.public_model === name)
}

function clearPriceFields() {
  form.cost_input_price = ''
  form.cost_output_price = ''
  form.cost_unit_price = ''
  form.list_input = ''
  form.list_output = ''
  form.list_cache = ''
  form.list_cache_write = ''
  form.list_reasoning = ''
  form.list_tool = ''
  form.list_unit = ''
  showMore.value = false
}

function pickModality(next) {
  if (shapeLocked.value || next === form.modality) return
  form.modality = next
  clearPriceFields()
}

function unitCost(value) {
  const s = String(value ?? '').trim()
  return s === '' ? null : s
}

function listedOrNull(value) {
  const s = String(value ?? '').trim()
  if (!s) return null
  return fromMillionPrice(s)
}

function plainMoney(value) {
  const s = String(value ?? '').trim()
  if (!s) return ''
  const n = Number(s)
  if (!Number.isFinite(n) || n < 0) throw new FormError('价格需为非负数字')
  return n.toFixed(8)
}

function upstreamPriceText(item) {
  const modality = item.modality || 'chat'
  if (isMedia(modality)) {
    if (item.cost_unit_price == null || item.cost_unit_price === '') return '—'
    const unit = { image: '元/张', video: '元/秒', speech: '元/万字符' }[modality]
    return `${Number(item.cost_unit_price)} ${unit}`
  }
  const inn = item.cost_input_price ? toMillionPrice(item.cost_input_price) : ''
  const out = item.cost_output_price ? toMillionPrice(item.cost_output_price) : ''
  if (modality === 'embedding') return inn ? `入 ${inn}` : '—'
  if (!inn && !out) return '—'
  return `入 ${inn || '0'} / 出 ${out || '0'}`
}

function priceFor(model) {
  const name = String(model || '').trim()
  if (!name) return null
  return prices.value.find((row) => row.public_model === name && !row.tenant_id) || null
}

function formatList(price, modality) {
  if (!price) return '未定价'
  if (isMedia(modality)) {
    if (!price.bill_unit || !(Number(price.unit_price) > 0)) return '未定价'
    return `${Number(price.unit_price)} 元/${billUnitLabel(price.bill_unit) || price.bill_unit}`
  }
  const inn = Number(price.input_price) > 0 ? `入 ${millionPriceLabel(price.input_price)}` : ''
  const cacheRaw = modality === 'chat' ? meterListed(price.rules, 'cache_read') : ''
  const cache = cacheRaw !== '' ? `缓存 ${cacheRaw} 元/百万` : ''
  const out = modality === 'embedding' ? '' : (Number(price.output_price) > 0 ? `出 ${millionPriceLabel(price.output_price)}` : '')
  return [inn, cache, out].filter(Boolean).join(' / ') || '未定价'
}

function groupModality(group) {
  let best = 'chat'
  for (const row of group.rows || []) {
    const modality = row.modality || 'chat'
    if (modalityRank(modality) >= modalityRank(best)) best = modality
  }
  return best
}

function groupListText(group) {
  return formatList(priceFor(group.model), groupModality(group))
}

function priceMatchesShape(price, modality) {
  if (!price) return true
  const meta = modalityMeta(modality)
  if (isMedia(modality)) return price.bill_unit === meta.billUnit && Number(price.unit_price) > 0
  return !price.bill_unit
}

function meterMap(rules) {
  let doc = rules
  if (!doc) return {}
  if (typeof doc === 'string') {
    try { doc = JSON.parse(doc) } catch { return {} }
  }
  const meters = doc.meters || {}
  const out = {}
  for (const key of Object.keys(meters)) out[key] = Number(meters[key]?.price)
  return out
}

function sameMeters(a, b) {
  const left = meterMap(a)
  const right = meterMap(b)
  const keys = new Set([...Object.keys(left), ...Object.keys(right)])
  for (const key of keys) {
    const av = left[key]
    const bv = right[key]
    if (!Number.isFinite(av) && !Number.isFinite(bv)) continue
    if (!Number.isFinite(av) || !Number.isFinite(bv) || Math.abs(av - bv) > 1e-8) return false
  }
  return true
}

function listTouched() {
  return [form.list_input, form.list_output, form.list_cache, form.list_cache_write, form.list_reasoning, form.list_tool, form.list_unit]
    .some((value) => String(value ?? '').trim() !== '')
}

function listReady() {
  if (isMedia(form.modality)) return Number(form.list_unit) > 0
  if (form.modality === 'embedding') return String(form.list_input).trim() !== '' && Number(form.list_input) >= 0
  return String(form.list_input).trim() !== '' && String(form.list_output).trim() !== '' && Number(form.list_input) >= 0 && Number(form.list_output) >= 0
}

function clonedRules() {
  const price = priceFor(String(form.public_model || '').trim())
  if (!price || price.bill_unit) return {}
  let doc = price.rules
  if (!doc) return {}
  if (typeof doc === 'string') {
    try { doc = JSON.parse(doc) } catch { return {} }
  }
  try { return JSON.parse(JSON.stringify(doc)) } catch { return {} }
}

function rulesWorthSending(doc) {
  if (!doc) return false
  if (doc.meters && Object.keys(doc.meters).length) return true
  if (Array.isArray(doc.time_windows) && doc.time_windows.length) return true
  if (Array.isArray(doc.tiers) && doc.tiers.length) return true
  return false
}

function listPayload() {
  const model = String(form.public_model || '').trim()
  if (isMedia(form.modality)) {
    return {
      public_model: model,
      currency: 'CNY',
      input_price: '0',
      output_price: '0',
      unit_price: plainMoney(form.list_unit),
      bill_unit: activeModality.value.billUnit,
    }
  }
  const doc = clonedRules()
  if (form.modality === 'chat') {
    const meters = {}
    if (String(form.list_cache).trim() !== '') meters.cache_read = { price: fromMillionPrice(form.list_cache) }
    if (String(form.list_cache_write).trim() !== '') meters.cache_write = { price: fromMillionPrice(form.list_cache_write) }
    if (String(form.list_reasoning).trim() !== '') meters.reasoning = { price: fromMillionPrice(form.list_reasoning) }
    if (String(form.list_tool).trim() !== '') meters.tool_call = { price: plainMoney(form.list_tool), unit: 'count' }
    if (Object.keys(meters).length) doc.meters = meters
    else delete doc.meters
  } else {
    delete doc.meters
  }
  const body = {
    public_model: model,
    currency: 'CNY',
    input_price: fromMillionPrice(form.list_input),
    output_price: form.modality === 'embedding' ? '0' : fromMillionPrice(form.list_output),
  }
  if (rulesWorthSending(doc)) body.rules = doc
  return body
}

function sameList(existing, body) {
  if (!existing) return false
  if ((existing.bill_unit || '') !== (body.bill_unit || '')) return false
  if (body.bill_unit) return Math.abs(Number(existing.unit_price) - Number(body.unit_price)) < 1e-8
  if (Math.abs(Number(existing.input_price) - Number(body.input_price)) > 1e-8) return false
  if (Math.abs(Number(existing.output_price) - Number(body.output_price)) > 1e-8) return false
  return sameMeters(existing.rules, body.rules)
}

function fillList(model) {
  const price = priceFor(model)
  if (!price) return
  if (isMedia(form.modality)) {
    if (price.bill_unit === activeModality.value.billUnit) form.list_unit = price.unit_price || ''
    return
  }
  if (price.bill_unit) return
  form.list_input = price.input_price != null && price.input_price !== '' ? toMillionPrice(price.input_price) : ''
  if (form.modality !== 'embedding') {
    form.list_output = price.output_price != null && price.output_price !== '' ? toMillionPrice(price.output_price) : ''
  }
  if (form.modality === 'chat') {
    form.list_cache = meterListed(price.rules, 'cache_read')
    form.list_cache_write = meterListed(price.rules, 'cache_write')
    form.list_reasoning = meterListed(price.rules, 'reasoning')
    form.list_tool = meterListed(price.rules, 'tool_call')
    showMore.value = [form.list_cache_write, form.list_reasoning, form.list_tool].some((value) => String(value).trim() !== '')
  }
}

function routeCosts() {
  if (isMedia(form.modality)) {
    return { cost_input_price: null, cost_output_price: null, cost_unit_price: unitCost(form.cost_unit_price) }
  }
  return {
    cost_input_price: listedOrNull(form.cost_input_price),
    cost_output_price: form.modality === 'embedding' ? null : listedOrNull(form.cost_output_price),
    cost_unit_price: null,
  }
}

function siblingCosts(modality, item) {
  if (isMedia(modality)) {
    return { cost_input_price: null, cost_output_price: null, cost_unit_price: item.cost_unit_price || null }
  }
  return {
    cost_input_price: item.cost_input_price || null,
    cost_output_price: modality === 'embedding' ? null : (item.cost_output_price || null),
    cost_unit_price: null,
  }
}

function tenantText(item) {
  if (!item.tenant_id) return '公共'
  const hit = tenants.value.find((t) => Number(t.id) === Number(item.tenant_id))
  return hit ? `${hit.name} (${item.tenant_id})` : String(item.tenant_id)
}

function sameTenant(row, tenantID) {
  return Number(row.tenant_id || 0) === Number(tenantID || 0)
}

// The mappings are grouped per public model and the traffic share, the sibling
// checks and the channel picker all need every row of a group, so this page keeps
// loading the whole list (no `page`) and the search box only narrows what is
// shown: a model stays whole when any of its rows matches.
const search = ref('')

function matchesSearch(item, needle) {
  return [item.public_model, item.upstream_model, item.channel_name].some((v) => String(v || '').toLowerCase().includes(needle))
}

const groups = computed(() => {
  const map = new Map()
  const needle = search.value.trim().toLowerCase()
  const hits = needle ? new Set(items.value.filter((item) => matchesSearch(item, needle)).map((item) => item.public_model)) : null
  for (const item of items.value) {
    if (hits && !hits.has(item.public_model)) continue
    if (!map.has(item.public_model)) {
      map.set(item.public_model, { model: item.public_model, rows: [] })
    }
    map.get(item.public_model).rows.push(item)
  }
  return [...map.values()]
})

const availableChannels = computed(() => {
  const taken = new Set(
    items.value
      .filter((r) => r.public_model === (form.public_model || attachTo.value) && r.id !== form.id && sameTenant(r, form.tenant_id))
      .map((r) => r.channel_id),
  )
  return channels.value.filter((ch) => !taken.has(ch.id) || ch.id === form.channel_id)
})
const pickedProvider = computed(() => {
  const ch = channels.value.find((c) => Number(c.id) === Number(form.channel_id))
  if (!ch?.provider_code) return null
  return providers.value.find((p) => p.code === ch.provider_code) || null
})
const templateIDs = computed(() => (pickedProvider.value && !pickedProvider.value.manual_upstream ? pickedProvider.value.models || [] : []))
const litellmChannel = computed(() => {
  const ch = channels.value.find((c) => Number(c.id) === Number(form.channel_id))
  return ch?.adapter === 'litellm'
})
watch(litellmChannel, (on) => {
  if (!on || shapeLocked.value) return
  if (!['chat', 'completion', 'embedding'].includes(form.modality)) form.modality = 'chat'
})
const modalityChoices = computed(() => (
  litellmChannel.value ? MODALITIES.filter((item) => item.value === 'chat' || item.value === 'completion' || item.value === 'embedding') : MODALITIES
))
const upstreamHint = computed(() => {
  if (litellmChannel.value) return '填写内部协议转换别名，须带厂商前缀，例如 anthropic/claude-sonnet。客户价目挂在对外模型名上。'
  return pickedProvider.value?.manual_upstream ? '上游模型填接入点或厂商文档中的模型名。' : ''
})
const jimengChannel = computed(() => {
  const ch = channels.value.find((c) => Number(c.id) === Number(form.channel_id))
  if (!ch) return false
  return ch.adapter === 'volc_visual' || String(ch.base_url || '').includes('visual.volcengineapi.com')
})
function useJimeng() {
  form.upstream_model = 'jimeng_t2i_v40'
  if (!shapeLocked.value && form.modality !== 'image') pickModality('image')
}
const channelSelectOptions = computed(() => channelOptions(availableChannels.value).map((o) => {
  const ch = availableChannels.value.find((c) => c.id === o.value)
  const kind = ch?.adapter === 'litellm' ? ' · 内部协议转换' : ''
  return { ...o, label: ch ? `${ch.name} (${ch.status}${kind})` : o.label }
}))

function accessLabel(item) {
  const ch = channels.value.find((c) => c.id === item.channel_id)
  if (ch?.adapter === 'litellm') return '内部协议转换'
  if (ch?.adapter === 'volc_visual') return '即梦视觉'
  return ''
}

function channelDot(item) {
  const ch = channels.value.find((c) => c.id === item.channel_id)
  if (!ch) return 'gray'
  if (ch.status !== 'enabled' || item.status !== 'enabled') return 'gray'
  return ch.health?.color || 'gray'
}

function sharePct(item, group) {
  if (item.status !== 'enabled') return 0
  const mine = Number(item.tenant_id || 0)
  let total = 0
  for (const row of group.rows) {
    if (row.status !== 'enabled') continue
    const owner = Number(row.tenant_id || 0)
    if (owner !== 0 && owner !== mine) continue
    total += Math.max(1, row.weight || 1)
  }
  if (!total) return 0
  return Math.round((Math.max(1, item.weight || 1) / total) * 100)
}

async function load() {
  const routes = await api.listRoutes()
  items.value = routes.items || []
  const extra = []
  if (hasCap('channel.read')) {
    extra.push(api.listChannels().then((ch) => { channels.value = ch.items || [] }))
    extra.push(api.listChannelProviders().then((data) => { providers.value = data.items || [] }).catch(() => { providers.value = [] }))
  }
  if (hasCap('tenant.read')) extra.push(api.listTenants().then((ten) => { tenants.value = ten.items || [] }))
  if (canReadPrice.value) extra.push(api.effectivePrices().then((data) => { prices.value = data.items || [] }).catch(() => { prices.value = [] }))
  if (!portal.value && hasCap('route.read')) {
    extra.push(api.listRoutePolicies().then((data) => { policies.value = data.items || [] }).catch(() => { policies.value = [] }))
  }
  await Promise.all(extra)
}

function emptyPolicy() {
  return { id: null, scope: 'model', tenant_id: '', public_model: '', failover_attempts: '', sticky: '', cache: '', status: 'enabled' }
}

function startPolicy() {
  requestLeave(() => {
    routeDetail.value = null
    editing.value = false
    Object.assign(policy, emptyPolicy())
    presentPolicy(false)
  })
}

function editPolicy(row) {
  requestLeave(() => {
    routeDetail.value = null
    editing.value = false
    Object.assign(policy, emptyPolicy(), {
      id: row.id,
      scope: row.scope,
      tenant_id: row.tenant_id || '',
      public_model: row.public_model || '',
      failover_attempts: row.failover_attempts ?? '',
      sticky: row.sticky || '',
      cache: row.cache || '',
      status: row.status || 'enabled',
    })
    presentPolicy(false)
  })
}

async function savePolicy() {
  policySaving.value = true
  error.value = ''
  try {
    const attempts = String(policy.failover_attempts ?? '').trim()
    const body = {
      scope: policy.scope,
      status: policy.status,
      tenant_id: policy.scope === 'model' ? null : Number(policy.tenant_id),
      public_model: policy.scope === 'tenant' ? null : String(policy.public_model || '').trim(),
      failover_attempts: attempts === '' ? null : Number(attempts),
      sticky: policy.sticky || null,
      cache: policy.cache || null,
    }
    if (policy.id) await api.updateRoutePolicy(policy.id, body)
    else await api.createRoutePolicy(body)
    sessionDraft.settle(policySlot())
    policyEditing.value = false
    toast.success('策略已保存，网关将在数秒内拉取新快照')
    await load()
  } catch (e) {
    if (isInputProblem(e)) error.value = e.message
    else toast.error(e)
  } finally {
    policySaving.value = false
  }
}

async function removePolicy(row) {
  const ok = await askConfirm({ title: '删除策略', message: '删除后这一范围恢复沿用进程配置。', confirmText: '删除' })
  if (!ok) return
  try {
    await api.deleteRoutePolicy(row.id)
    toast.success('已删除')
    await load()
  } catch (e) {
    toast.error(e)
  }
}

function startCreate() {
  requestLeave(() => {
    routeDetail.value = null
    policyEditing.value = false
    attachTo.value = ''
    Object.assign(form, emptyForm())
    showMore.value = false
    presentRoute(false)
  })
}

function startAdd(model) {
  requestLeave(() => {
    routeDetail.value = null
    policyEditing.value = false
    attachTo.value = model
    const hit = items.value.find((row) => row.public_model === model)
    Object.assign(form, emptyForm(), {
      public_model: model,
      upstream_model: model,
      weight: 1,
      modality: hit?.modality || 'chat',
    })
    showMore.value = false
    presentRoute(false)
  })
}

function startEdit(item) {
  requestLeave(() => {
    routeDetail.value = null
    policyEditing.value = false
    attachTo.value = item.public_model
    Object.assign(form, emptyForm(), {
      id: item.id,
      origin_modality: item.modality || 'chat',
      public_model: item.public_model,
      upstream_model: item.upstream_model,
      channel_id: item.channel_id,
      status: item.status,
      weight: item.weight || 1,
      priority: item.priority || 0,
      tenant_id: item.tenant_id || '',
      cost_coef: item.cost_coef == null ? '' : item.cost_coef,
      modality: item.modality || 'chat',
      cost_input_price: !isMedia(item.modality) && item.cost_input_price ? toMillionPrice(item.cost_input_price) : '',
      cost_output_price: !isMedia(item.modality) && item.modality !== 'embedding' && item.cost_output_price ? toMillionPrice(item.cost_output_price) : '',
      cost_unit_price: isMedia(item.modality) ? (item.cost_unit_price || '') : '',
    })
    fillList(item.public_model)
    presentRoute(false)
  })
}

watch(() => String(form.public_model || '').trim(), (name) => {
  if (!editing.value || form.id) return
  const hit = items.value.find((row) => row.public_model === name)
  if (!hit) return
  const next = hit.modality || 'chat'
  if (form.modality !== next) {
    form.modality = next
    clearPriceFields()
  }
})

async function save() {
  saving.value = true
  error.value = ''
  const draftSlot = routeSlot()
  try {
    if (!shapeLocked.value && canPublish.value && listTouched() && !listReady()) {
      throw new FormError(isMedia(form.modality) ? '请填写大于 0 的单价，或留空暂不发布' : '请把该类型的定价填完整，或全部留空')
    }
    if (litellmChannel.value) {
      if (!['chat', 'completion', 'embedding'].includes(form.modality || 'chat')) {
        throw new FormError('协议转换渠道只支持对话、补全和向量')
      }
      if (!String(form.upstream_model || '').includes('/')) {
        throw new FormError('上游模型须是厂商前缀/模型名')
      }
    }
    const model = String(form.public_model || '').trim()
    const siblings = items.value.filter((row) => row.public_model === model && row.id !== form.id)
    const modalityChanged = siblings.some((row) => (row.modality || 'chat') !== form.modality)
      || (!!form.id && form.origin_modality && form.origin_modality !== form.modality)
    const existing = priceFor(model)
    const warns = []
    if (modalityChanged && existing && !priceMatchesShape(existing, form.modality) && !(canPublish.value && listReady())) {
      warns.push('已有定价与新能力的计费方式不一致，本次不改定价，调用仍按旧价结算')
    }
    if (modalityChanged && siblings.length) {
      warns.push(`已有 ${siblings.length} 条渠道会一并改为${modalityLabel(form.modality)}，并清掉不再适用的上游成本`)
    }
    if (warns.length) {
      const ok = await askConfirm({
        level: 'caution',
        title: '保存会影响已有映射',
        message: `对外模型「${model}」：`,
        impact: warns,
        confirmText: '继续保存',
      })
      if (!ok) return
    }
    const tenantID = String(form.tenant_id ?? '').trim()
    const coef = String(form.cost_coef ?? '').trim()
    const body = {
      public_model: model,
      upstream_model: form.upstream_model,
      channel_id: form.channel_id,
      status: form.status,
      weight: Number(form.weight) || 1,
      priority: form.priority === '' || form.priority == null ? 0 : Number(form.priority),
      tenant_id: tenantID === '' || Number(tenantID) <= 0 ? null : Number(tenantID),
      cost_coef: coef === '' || Number.isNaN(Number(coef)) ? null : Number(coef),
      ...routeCosts(),
      modality: form.modality || 'chat',
    }
    const saved = form.id ? await api.updateRoute(form.id, body) : await api.createRoute(body)
    if (saved?.id) form.id = saved.id
    for (const row of siblings) {
      if ((row.modality || 'chat') === form.modality) continue
      await api.updateRoute(row.id, {
        public_model: row.public_model,
        upstream_model: row.upstream_model,
        channel_id: row.channel_id,
        status: row.status,
        weight: row.weight || 1,
        tenant_id: row.tenant_id || null,
        cost_coef: row.cost_coef == null ? null : row.cost_coef,
        ...siblingCosts(form.modality, row),
        modality: form.modality,
      })
    }
    let published = false
    if (!shapeLocked.value && canPublish.value && listReady()) {
      const priceBody = listPayload()
      if (!sameList(existing, priceBody)) {
        const created = await api.createPrice(priceBody)
        await api.publishPrice(created.id, {})
        published = true
      }
    }
    sessionDraft.settle(draftSlot)
    editing.value = false
    toast.success(published ? '已保存，定价已更新' : '已保存，网关将在数秒内拉取新快照')
    await load()
  } catch (e) {
    if (isInputProblem(e)) error.value = e.message
    else toast.error(e)
  } finally {
    saving.value = false
  }
}

async function persistWeight(item, weight) {
  const next = Math.min(1000, Math.max(1, weight))
  try {
    await api.updateRoute(item.id, {
      public_model: item.public_model,
      upstream_model: item.upstream_model,
      channel_id: item.channel_id,
      status: item.status,
      weight: next,
      tenant_id: item.tenant_id || null,
      cost_coef: item.cost_coef == null ? null : item.cost_coef,
      cost_input_price: item.cost_input_price || null,
      cost_output_price: item.cost_output_price || null,
      cost_unit_price: item.cost_unit_price || null,
      modality: item.modality || 'chat',
    })
    item.weight = next
  } catch (e) {
    toast.error(e)
    await load()
  }
}

async function nudge(item, delta) {
  await persistWeight(item, (item.weight || 1) + delta)
}

async function onWeightInput(item, ev) {
  const n = Number(ev.target.value)
  await persistWeight(item, Number.isFinite(n) ? n : item.weight)
}

async function remove(item) {
  const label = `${item.public_model} → ${item.channel_name}`
  const ok = await askConfirm({
    level: 'danger',
    title: '删除模型映射',
    message: `删除映射「${label}」。`,
    impact: ['该渠道不再承载这个对外模型', '不能撤销，需要时只能重新创建'],
    expect: String(item.public_model),
    confirmText: '确认删除',
  })
  if (!ok) return
  error.value = ''
  try {
    await api.deleteRoute(item.id)
    toast.success('已删除')
    await load()
  } catch (e) {
    toast.error(e)
  }
}

onMounted(async () => {
  try { await load() } catch (e) { error.value = e.message }
})
</script>
