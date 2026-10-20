<template>
  <section class="card">
    <p v-if="!portal" class="lead tight">Token 按元 / 百万 tokens 填写（保存为元 / 千 tokens）。峰谷、阶梯写在规则里；已发布价不可改。</p>
    <div v-if="error" class="alert err">{{ error }}</div>
    <div v-if="notice" class="alert ok">{{ notice }}</div>

    <div v-if="portal">
      <p class="muted tiny" style="margin-bottom:12px;">单位：元 / 百万 tokens · 合同价优先于刊例</p>
      <div class="table-wrap">
        <table>
          <thead>
            <tr>
              <th>模型</th>
              <th class="num">输入 / 百万</th>
              <th class="num">输出 / 百万</th>
              <th>来源</th>
              <th>币种</th>
              <th>版本</th>
            </tr>
          </thead>
          <tbody>
            <tr v-if="!effective.length">
              <td colspan="6" class="muted">还没有已发布的生效价。</td>
            </tr>
            <tr v-for="item in effective" :key="'eff-' + item.id">
              <td class="mono">
                {{ item.public_model }}
                <div class="muted tiny" v-if="ruleHint(item)">{{ ruleHint(item) }}</div>
              </td>
              <td class="num money">{{ toMillionPrice(item.input_price) }}</td>
              <td class="num money">{{ toMillionPrice(item.output_price) }}</td>
              <td>{{ item.tenant_id ? '合同价' : '刊例价' }}</td>
              <td class="muted">{{ item.currency }}</td>
              <td class="mono">v{{ item.version }}</td>
            </tr>
          </tbody>
        </table>
      </div>
    </div>

    <template v-else>
    <div class="kind-switch" role="tablist" aria-label="价格工作台">
      <button type="button" :class="{ 'is-on': tab === 'list' }" @click="tab = 'list'">刊例价</button>
      <button type="button" :class="{ 'is-on': tab === 'contract' }" @click="tab = 'contract'">合同价</button>
      <button type="button" :class="{ 'is-on': tab === 'quote' }" @click="tab = 'quote'">试算</button>
      <button type="button" :class="{ 'is-on': tab === 'fx' }" @click="openFX">汇率</button>
    </div>

    <div v-if="tab === 'list' || tab === 'contract'" class="toolbar">
      <button v-if="canPublish" class="btn" type="button" @click="startCreate">新建草稿</button>
      <label class="inline-filter">
        映射模型
        <SearchSelect
          v-model="modelPick"
          :options="modelOptions"
          placeholder="全部模型"
          search-placeholder="搜索对外模型名"
          clearable
          empty-label="全部模型"
          compact
          @change="onPickModel"
        />
      </label>
      <label class="inline-filter grow">
        关键词
        <input v-model="modelKeyword" list="price-filter-models" placeholder="输入过滤模型名或 SKU" autocomplete="off" />
        <datalist id="price-filter-models">
          <option v-for="m in mappedModels" :key="'f-' + m" :value="m" />
        </datalist>
      </label>
    </div>
    <p v-if="(tab === 'list' || tab === 'contract') && !mappedModels.length" class="muted tiny">还没有映射模型。先到映射页登记对外名，这里的下拉才会有选项；也可以先手填一个名字。</p>

    <form v-if="editing && (tab === 'list' || tab === 'contract')" class="inset-form" @submit.prevent="save">
      <div class="kind-switch" role="tablist" aria-label="价格类型">
        <button type="button" :class="{ 'is-on': form.kind === 'token' }" :disabled="!!form.id" @click="setKind('token')">模型 Token</button>
        <button type="button" :class="{ 'is-on': form.kind === 'resource' }" :disabled="!!form.id || tab === 'contract'" @click="setKind('resource')">资源商品</button>
      </div>

      <div class="grid2">
        <div v-if="form.kind === 'token'">
          <label>对外模型</label>
          <SearchSelect
            v-model="form.public_model"
            :options="modelOptions"
            placeholder="Token 价格填映射里的对外名"
            search-placeholder="搜索或输入对外名"
            :required="form.kind === 'token'"
            :disabled="!!form.id"
            allow-custom
          />
          <p class="muted tiny" v-if="form.public_model && alignState(form.public_model) === 'missing'">
            这个名字还不在映射里。能存草稿，但客户端请求必须用同一个 model，否则对不上价。
          </p>
          <p class="muted tiny" v-else-if="alignState(form.public_model) === 'down'">
            映射里有这个名字，但未启用或渠道不在线，模型广场不会展示。
          </p>
          <p class="muted tiny" v-else-if="alignState(form.public_model) === 'live'">已启用，模型广场和客户看到的是这个名字。</p>
        </div>
        <div v-else>
          <label>资源 SKU</label>
          <SearchSelect
            v-model="form.sku_code"
            :options="skuOptions"
            placeholder="从目录选择 GPU / 存储 / 网络"
            search-placeholder="搜索名称或 sku_code"
            :required="form.kind === 'resource'"
            :disabled="!!form.id"
            allow-custom
            @change="onSkuChange"
          />
          <p class="muted tiny" v-if="selectedSku">
            {{ typeLabel(selectedSku.resource_type) }} · {{ billLabel(selectedSku.billing_mode) }} · {{ billUnitLabel(selectedSku.bill_unit) }}。单价不在目录里填。
          </p>
          <p class="muted tiny" v-else-if="form.sku_code">
            目录里没有这个编码。能存草稿，选好单位以免填错口径。
          </p>
          <p class="muted tiny" v-else-if="!resourceSkus.length">
            还没有资源 SKU。可手填编码，或先到目录页上架 GPU / 存储 / 网络。
          </p>
          <p class="muted tiny" v-else>目录里的商品用这个字段找生效价，不要在 SKU 上另写一份单价。</p>
        </div>
        <div>
          <label>币种</label>
          <SearchSelect
            v-model="form.currency"
            :options="currencyOptions"
            placeholder="选择币种"
            search-placeholder="搜索币种、国家或代码"
            required
          />
          <p class="muted tiny">标价币与租户结算币不同时，按已发布汇率换算。相同则汇率为 1。</p>
        </div>
        <template v-if="form.kind === 'token'">
          <div>
            <label>输入价 / 百万 tokens</label>
            <input v-model="form.input_price" inputmode="decimal" placeholder="例如 1，即 1 元 / 百万 tokens" />
            <p class="muted tiny">按刊例填写。Freeze / Charge 仍按实际 token 数精确结算。</p>
          </div>
          <div>
            <label>输出价 / 百万 tokens</label>
            <input v-model="form.output_price" inputmode="decimal" placeholder="例如 4" />
          </div>
          <div v-if="tab === 'contract'">
            <label>合同租户</label>
            <TenantSelect v-if="canPickTenant" v-model="form.tenant_id" :tenants="tenants" :disabled="!!form.id" required placeholder="选择租户" />
            <input v-else v-model="form.tenant_id" inputmode="numeric" :disabled="!!form.id" placeholder="租户 ID" required />
            <p class="muted tiny">合同价整行覆盖刊例价。租户不能自己发布。</p>
          </div>
          <div>
            <label>缓存读 / 百万 tokens</label>
            <input v-model="form.cache_read" inputmode="decimal" placeholder="留空则按输入价拆出" />
          </div>
          <div>
            <label>缓存写 / 百万 tokens</label>
            <input v-model="form.cache_write" inputmode="decimal" placeholder="留空则按输入价拆出" />
          </div>
          <div>
            <label>推理 / 百万 tokens</label>
            <input v-model="form.reasoning" inputmode="decimal" placeholder="留空则按输出价拆出" />
          </div>
          <div>
            <label>工具调用 / 次</label>
            <input v-model="form.tool_call" inputmode="decimal" placeholder="留空则不单独计价" />
            <p class="muted tiny">填 0 才是免费。留空表示次数不另收费。</p>
          </div>
        </template>
        <div v-else>
          <label>资源单价 / {{ billUnitLabel(form.bill_unit) || '计费单位' }}</label>
          <div class="price-amount">
            <input v-model="form.unit_price" inputmode="decimal" :placeholder="unitPlaceholder" required />
            <select v-model="form.bill_unit" :disabled="unitLocked" :title="unitLocked ? '单位来自目录 SKU' : '选择计费单位'">
              <option v-for="u in unitOptions" :key="u.value" :value="u.value">{{ u.label }}</option>
            </select>
          </div>
          <p class="muted tiny">{{ unitHint }}</p>
        </div>
      </div>
      <div v-if="form.kind === 'token'" class="rule-block">
        <h2 class="section-label">峰谷</h2>
        <p class="muted tiny">星期 1 是周一，7 是周日。结束时刻不包含在内。跨午夜拆成两段，重叠的窗口发不出去。</p>
        <div v-for="(w, i) in form.windows" :key="'w-' + i" class="grid2">
          <div>
            <label>星期</label>
            <input v-model="w.days" placeholder="1-5" />
          </div>
          <div>
            <label>开始</label>
            <input v-model="w.start" placeholder="08:00" />
          </div>
          <div>
            <label>结束</label>
            <input v-model="w.end" placeholder="22:00" />
          </div>
          <div>
            <label>系数</label>
            <input v-model="w.coef" inputmode="decimal" placeholder="1.2" />
          </div>
          <div>
            <button class="btn link" type="button" @click="form.windows.splice(i, 1)">删除时段</button>
          </div>
        </div>
        <button class="btn secondary btn-sm" type="button" @click="form.windows.push({ days: '1-5', start: '08:00', end: '22:00', coef: '1.2' })">加时段</button>

        <h2 class="section-label">累进阶梯</h2>
        <p class="muted tiny">按本账期已结算 tokens 累进。最后一档上限留空。工具调用不进阶梯。</p>
        <div v-for="(t, i) in form.tiers" :key="'t-' + i" class="grid2">
          <div>
            <label>上限 tokens</label>
            <input v-model="t.upto" inputmode="numeric" :placeholder="i === form.tiers.length - 1 ? '留空表示无上限' : '1000000'" />
          </div>
          <div>
            <label>系数</label>
            <input v-model="t.coef" inputmode="decimal" placeholder="1" />
          </div>
          <div>
            <button class="btn link" type="button" @click="form.tiers.splice(i, 1)">删除档位</button>
          </div>
        </div>
        <button class="btn secondary btn-sm" type="button" @click="form.tiers.push({ upto: '', coef: '1' })">加档位</button>
      </div>
      <div class="actions" style="margin-top: 14px;">
        <button class="btn secondary" type="button" @click="editing = false">取消</button>
        <button class="btn" type="submit" :disabled="saving">保存草稿</button>
      </div>
    </form>

    <h2 v-if="tab === 'list' || tab === 'contract'" class="section-label">当前生效</h2>
    <div v-if="tab === 'list' || tab === 'contract'" class="table-wrap">
      <table>
        <thead>
          <tr>
            <th>模型 / SKU</th>
            <th class="num">输入价 / 百万</th>
            <th class="num">输出价 / 百万</th>
            <th class="num">资源单价</th>
            <th>币种</th>
            <th>版本</th>
            <th>状态</th>
            <th v-if="canPublish">操作</th>
          </tr>
        </thead>
        <tbody>
          <tr v-if="filteredCurrent.length === 0">
            <td :colspan="canPublish ? 8 : 7" class="muted">没有匹配的生效价。网关 Freeze 找不到已发布价时会拒绝请求。</td>
          </tr>
          <tr v-for="item in filteredCurrent" :key="'cur-' + item.id">
            <td class="mono">
              {{ item.public_model }}
              <div class="muted tiny" v-if="item.sku_code">{{ skuRowHint(item) }}</div>
              <div class="muted tiny" v-if="item.tenant_id">合同 · 租户 #{{ item.tenant_id }}{{ tenantName(item.tenant_id) }}</div>
              <div class="muted tiny" v-if="ruleHint(item)">{{ ruleHint(item) }}</div>
            </td>
            <td class="num money">{{ toMillionPrice(item.input_price) }}</td>
            <td class="num money">{{ toMillionPrice(item.output_price) }}</td>
            <td class="num money">
              <template v-if="item.unit_price">
                {{ formatMoney(item.unit_price) }}
                <div class="muted tiny" v-if="skuUnitLabel(item)">/ {{ skuUnitLabel(item) }}</div>
              </template>
              <template v-else>—</template>
            </td>
            <td class="muted">
              <span class="ccy-inline">
                <FlagMark :code="currencyMeta(item.currency).flag" />
                {{ item.currency }}
              </span>
            </td>
            <td class="mono">v{{ item.version }}</td>
            <td><span class="badge tone-available">生效</span></td>
            <td v-if="canPublish">
              <button class="btn link" type="button" @click="startFrom(item)">调价</button>
              <button class="btn link" type="button" @click="retire(item)">停售</button>
            </td>
          </tr>
        </tbody>
      </table>
    </div>

    <form v-if="tab === 'quote'" class="inset-form" @submit.prevent="runQuote">
      <p class="muted tiny">试算走同一套批价，不写流水、不推进阶梯、不冻余额。</p>
      <div class="grid2">
        <div>
          <label>对外模型</label>
          <input v-model="quote.public_model" placeholder="或改填下面的价格 ID" />
        </div>
        <div>
          <label>价格 ID（可空）</label>
          <input v-model="quote.price_plan_id" inputmode="numeric" placeholder="空则取生效价" />
        </div>
        <div v-if="canPickTenant">
          <label>租户</label>
          <TenantSelect v-model="quote.tenant_id" :tenants="tenants" clearable empty-label="刊例价" placeholder="刊例价" />
        </div>
        <div>
          <label>假设已结算 tokens</label>
          <input v-model="quote.period_settled_tokens" inputmode="numeric" />
        </div>
        <div>
          <label>输入 tokens</label>
          <input v-model="quote.prompt_tokens" inputmode="numeric" />
        </div>
        <div>
          <label>输出 tokens</label>
          <input v-model="quote.completion_tokens" inputmode="numeric" />
        </div>
        <div>
          <label>缓存读</label>
          <input v-model="quote.cache_read_tokens" inputmode="numeric" />
        </div>
        <div>
          <label>缓存写</label>
          <input v-model="quote.cache_write_tokens" inputmode="numeric" />
        </div>
        <div>
          <label>推理 tokens</label>
          <input v-model="quote.reasoning_tokens" inputmode="numeric" />
        </div>
        <div>
          <label>工具调用次数</label>
          <input v-model="quote.tool_call_count" inputmode="numeric" />
        </div>
        <div>
          <label>发生时间（可空，按租户时区）</label>
          <input v-model="quote.occurred_at" type="datetime-local" />
        </div>
      </div>
      <div class="actions" style="margin-top: 14px;">
        <button class="btn" type="submit" :disabled="quoting">试算</button>
      </div>
      <div v-if="quoteResult" class="table-wrap" style="margin-top: 14px;">
        <p class="muted tiny">结算 {{ quoteResult.cost_real }} {{ quoteResult.currency }} · 标价 {{ quoteResult.list_amount }} {{ quoteResult.list_currency }} · 汇率 {{ quoteResult.fx_rate }}</p>
        <table>
          <thead>
            <tr>
              <th>计费项</th>
              <th class="num">数量</th>
              <th class="num">单价</th>
              <th class="num">阶梯</th>
              <th class="num">时段</th>
              <th class="num">标价金额</th>
            </tr>
          </thead>
          <tbody>
            <tr v-if="!(quoteResult.lines || []).length">
              <td colspan="6" class="muted">数量为 0，没有分项。</td>
            </tr>
            <tr v-for="(ln, i) in quoteResult.lines || []" :key="'q-' + i">
              <td>{{ meterLabel(ln.meter) }}</td>
              <td class="num mono">{{ ln.quantity }}</td>
              <td class="num mono">{{ ln.unit_price }}</td>
              <td class="num mono">{{ ln.tier_coef }}</td>
              <td class="num mono">{{ ln.time_coef }}</td>
              <td class="num money">{{ ln.list_amount }}</td>
            </tr>
          </tbody>
        </table>
      </div>
    </form>

    <div v-if="tab === 'fx'">
      <p class="muted tiny">汇率只追加。标价币和结算币相同不必建行。</p>
      <form v-if="canPublish" class="inset-form" @submit.prevent="saveFX">
        <div class="grid2">
          <div>
            <label>从</label>
            <input v-model="fx.from_ccy" maxlength="8" required />
          </div>
          <div>
            <label>到</label>
            <input v-model="fx.to_ccy" maxlength="8" required />
          </div>
          <div>
            <label>汇率</label>
            <input v-model="fx.rate" inputmode="decimal" required />
          </div>
          <div>
            <label>生效时间</label>
            <input v-model="fx.effective_from" type="datetime-local" required />
          </div>
          <div>
            <label>来源</label>
            <input v-model="fx.source" maxlength="64" />
          </div>
        </div>
        <div class="actions" style="margin-top: 14px;">
          <button class="btn" type="submit" :disabled="saving">追加汇率</button>
        </div>
      </form>
      <div class="table-wrap">
        <table>
          <thead>
            <tr><th>从</th><th>到</th><th class="num">汇率</th><th>生效</th><th>来源</th></tr>
          </thead>
          <tbody>
            <tr v-if="!rates.length"><td colspan="5" class="muted">还没有汇率。</td></tr>
            <tr v-for="row in rates" :key="row.id">
              <td class="mono">{{ row.from_ccy }}</td>
              <td class="mono">{{ row.to_ccy }}</td>
              <td class="num mono">{{ row.rate }}</td>
              <td>{{ formatTime(row.effective_from) }}</td>
              <td class="muted">{{ row.source || '—' }}</td>
            </tr>
          </tbody>
        </table>
      </div>
    </div>
    </template>
  </section>

  <section v-if="!portal && (tab === 'list' || tab === 'contract')" ref="versionsCard" class="card versions-fold" :class="{ open: versionsOpen }">
    <h2 class="section-label versions-heading">
      <button
        type="button"
        class="versions-toggle"
        :aria-expanded="versionsOpen"
        aria-controls="price-versions"
        :aria-label="(versionsOpen ? '收起全部版本' : '展开全部版本') + '，' + versionSummary + (draftCount ? '，' + draftCount + ' 个草稿' : '')"
        @click="versionsOpen = !versionsOpen"
      >
        <span class="versions-title">全部版本</span>
        <span class="versions-rule" aria-hidden="true"></span>
        <span class="versions-summary">{{ versionSummary }}</span>
        <span v-if="draftCount" class="badge warn">{{ draftCount }} 草稿</span>
        <span class="versions-action">{{ versionsOpen ? '收起' : '展开' }}</span>
        <span class="fold-chevron" aria-hidden="true"></span>
      </button>
    </h2>
    <div id="price-versions" class="versions-panel" :inert="!versionsOpen">
      <div class="versions-panel-inner">
    <div class="table-wrap">
      <table>
        <thead>
          <tr>
            <th>模型 / SKU</th>
            <th class="num">输入价 / 百万</th>
            <th class="num">输出价 / 百万</th>
            <th class="num">资源单价</th>
            <th>币种</th>
            <th>版本</th>
            <th>状态</th>
            <th v-if="canPublish">操作</th>
          </tr>
        </thead>
        <tbody>
          <tr v-if="filteredItems.length === 0">
            <td :colspan="canPublish ? 8 : 7" class="muted">没有匹配的价格版本。</td>
          </tr>
          <tr v-for="item in filteredItems" :key="item.id">
            <td class="mono">
              {{ item.public_model }}
              <div class="muted tiny" v-if="item.sku_code">{{ skuRowHint(item) }}</div>
              <div class="muted tiny" v-if="item.tenant_id">合同 · 租户 #{{ item.tenant_id }}{{ tenantName(item.tenant_id) }}</div>
              <div class="muted tiny" v-if="ruleHint(item)">{{ ruleHint(item) }}</div>
            </td>
            <td class="num money">{{ toMillionPrice(item.input_price) }}</td>
            <td class="num money">{{ toMillionPrice(item.output_price) }}</td>
            <td class="num money">
              <template v-if="item.unit_price">
                {{ formatMoney(item.unit_price) }}
                <div class="muted tiny" v-if="skuUnitLabel(item)">/ {{ skuUnitLabel(item) }}</div>
              </template>
              <template v-else>—</template>
            </td>
            <td class="muted">
              <span class="ccy-inline">
                <FlagMark :code="currencyMeta(item.currency).flag" />
                {{ item.currency }}
              </span>
            </td>
            <td class="mono">v{{ item.version }}</td>
            <td>
              <span class="badge" :class="statusTone(item.status)">{{ statusLabel(item.status) }}</span>
              <div class="muted tiny" v-if="item.effective_from">{{ formatTime(item.effective_from) }} 起</div>
            </td>
            <td v-if="canPublish">
              <button v-if="item.status === 'draft'" class="btn link" type="button" @click="startEdit(item)">编辑</button>
              <Can cap="price.publish">
                <button v-if="item.status === 'draft'" class="btn link" type="button" @click="publish(item)">发布</button>
              </Can>
              <button v-if="item.status === 'draft'" class="btn link" type="button" @click="removeDraft(item)">删除</button>
              <button v-if="item.status === 'published'" class="btn link" type="button" @click="startFrom(item)">以此新建草稿</button>
              <button v-if="item.status === 'retired'" class="btn link" type="button" @click="restore(item)">重新开售</button>
              <button v-if="item.status === 'retired'" class="btn link" type="button" @click="startFrom(item)">以此新建草稿</button>
            </td>
          </tr>
        </tbody>
      </table>
    </div>
      </div>
    </div>
  </section>
</template>

<script setup>
import { computed, nextTick, onMounted, reactive, ref, watch } from 'vue'
import { api } from '../api'
import { hasCap, session } from '../auth'
import TenantSelect from '../components/TenantSelect.vue'
import Can from '../components/Can.vue'
import SearchSelect from '../components/SearchSelect.vue'
import FlagMark from '../components/FlagMark.vue'
import { CURRENCY_OPTIONS, currencyMeta } from '../currency-options'
import { stringOptions } from '../select-options'
import { fromMillionPrice, toMillionPrice } from '../token-price'
import { RESOURCE_BILL_UNITS, billUnitLabel, billUnitMeta, defaultBillUnit } from '../bill-unit'

const currencyOptions = CURRENCY_OPTIONS
const modelOptions = computed(() => stringOptions(liveModels.value.length ? liveModels.value : mappedModels.value))

const items = ref([])
const current = ref([])
const effective = ref([])
const mappedModels = ref([])
const liveModels = ref([])
const routeNames = ref([])
const skus = ref([])
const tenants = ref([])
const rates = ref([])
const error = ref('')
const notice = ref('')
const editing = ref(false)
const saving = ref(false)
const quoting = ref(false)
const modelPick = ref('')
const modelKeyword = ref('')
const tab = ref('list')
const quoteResult = ref(null)
const portal = computed(() => session.data_scope?.type === 'tenant' || !hasCap('price.read'))
const canPublish = computed(() => hasCap('price.publish'))
const canPickTenant = computed(() => hasCap('tenant.read') && session.data_scope?.type !== 'tenant')
const form = reactive({
  id: null,
  kind: 'token',
  public_model: '',
  sku_code: '',
  currency: 'CNY',
  tenant_id: '',
  input_price: '',
  output_price: '',
  unit_price: '',
  bill_unit: 'gpu_second',
  cache_read: '',
  cache_write: '',
  reasoning: '',
  tool_call: '',
  windows: [],
  tiers: [],
})
const quote = reactive({
  public_model: '',
  price_plan_id: '',
  tenant_id: '',
  period_settled_tokens: '0',
  prompt_tokens: '',
  completion_tokens: '',
  cache_read_tokens: '',
  cache_write_tokens: '',
  reasoning_tokens: '',
  tool_call_count: '',
  occurred_at: '',
})
const fx = reactive({
  from_ccy: 'USD',
  to_ccy: 'CNY',
  rate: '',
  effective_from: '',
  source: '',
})

const resourceSkus = computed(() => skus.value.filter((s) => s.resource_type && s.resource_type !== 'token'))

const skuByCode = computed(() => {
  const map = new Map()
  for (const s of skus.value) {
    const code = String(s.sku_code || '').trim().toLowerCase()
    if (code) map.set(code, s)
  }
  return map
})

const skuOptions = computed(() => {
  const seen = new Set()
  const out = []
  for (const s of resourceSkus.value) {
    const code = String(s.sku_code || '').trim()
    if (!code || seen.has(code)) continue
    seen.add(code)
    out.push({
      value: code,
      label: s.name ? `${s.name}` : code,
      hint: `${code} · ${typeLabel(s.resource_type)} · ${billUnitLabel(s.bill_unit)}`,
      search: `${code} ${s.name || ''} ${s.resource_type || ''} ${s.bill_unit || ''}`,
    })
  }
  for (const row of [...items.value, ...current.value]) {
    const code = String(row.sku_code || '').trim()
    if (!code || seen.has(code)) continue
    const sku = findSku(code)
    if (sku?.resource_type === 'token') continue
    seen.add(code)
    out.push({
      value: code,
      label: code,
      hint: sku ? `${typeLabel(sku.resource_type)} · ${billUnitLabel(sku.bill_unit)}` : '价格里已有',
      search: code,
    })
  }
  return out
})

const selectedSku = computed(() => findSku(form.sku_code))
const unitLocked = computed(() => !!selectedSku.value)
const unitOptions = computed(() => {
  const list = [...RESOURCE_BILL_UNITS]
  const code = String(form.bill_unit || '').trim()
  if (code && !list.some((u) => u.value === code)) {
    list.push({ value: code, label: billUnitLabel(code) || code, hint: '' })
  }
  return list
})
const unitPlaceholder = computed(() => {
  const label = billUnitLabel(form.bill_unit)
  return label ? `例如每 ${label} 的单价` : '按量或包月规格价'
})
const unitHint = computed(() => {
  const meta = billUnitMeta(form.bill_unit)
  if (unitLocked.value) {
    return `${meta?.hint || ''} 单位来自目录 SKU，改单位请到目录页。`.trim()
  }
  return meta?.hint || '手填 SKU 时先选单位，避免把 GPU·秒和包月规格价填混。'
})

function findSku(code) {
  return skuByCode.value.get(String(code || '').trim().toLowerCase()) || null
}

function typeLabel(t) {
  return { token: 'Token', compute: 'GPU', storage: '存储', network: '网络' }[t] || t || ''
}

function billLabel(t) {
  return t === 'subscription' ? '包月按规格' : '按量'
}

function skuUnitLabel(item) {
  const sku = findSku(item.sku_code)
  if (sku?.bill_unit) return billUnitLabel(sku.bill_unit)
  return ''
}

function skuRowHint(item) {
  const sku = findSku(item.sku_code)
  if (sku) return `${item.sku_code} · ${typeLabel(sku.resource_type)}`
  return item.sku_code
}

function detectKind(item) {
  const sku = findSku(item.sku_code)
  if (sku) return sku.resource_type === 'token' ? 'token' : 'resource'
  if (String(item.sku_code || '').trim() && Number(item.unit_price || 0) > 0) return 'resource'
  return 'token'
}

function unitForItem(item) {
  const sku = findSku(item.sku_code)
  if (sku) return sku.bill_unit || defaultBillUnit(sku.resource_type, sku.billing_mode)
  return 'gpu_second'
}

function matchPrice(it) {
  const tid = Number(it.tenant_id || 0)
  if (tab.value === 'contract' && tid <= 0) return false
  if (tab.value === 'list' && tid > 0) return false
  const pick = modelPick.value.trim().toLowerCase()
  const key = modelKeyword.value.trim().toLowerCase()
  const n = String(it.public_model || '').toLowerCase()
  const sku = String(it.sku_code || '').toLowerCase()
  if (pick && n !== pick && sku !== pick) return false
  if (key && !n.includes(key) && !sku.includes(key)) return false
  return true
}

const filteredCurrent = computed(() => current.value.filter((it) => matchPrice(it)))
const filteredItems = computed(() => items.value.filter((it) => matchPrice(it)))
const draftCount = computed(() => filteredItems.value.filter((it) => it.status === 'draft').length)
const versionSummary = computed(() => {
  const n = filteredItems.value.length
  return n ? `${n} 条` : '没有匹配的版本'
})

const VERSIONS_OPEN_KEY = 'token-ops.prices.versions-open'
const versionsCard = ref(null)

function readVersionsOpen() {
  try {
    return localStorage.getItem(VERSIONS_OPEN_KEY) === '1'
  } catch {
    return false
  }
}

const versionsOpen = ref(readVersionsOpen())

watch(versionsOpen, (open) => {
  try {
    localStorage.setItem(VERSIONS_OPEN_KEY, open ? '1' : '0')
  } catch {
    /* 隐私模式写不进本地偏好时，仍按当前页的展开状态工作 */
  }
})

watch(tab, () => {
  editing.value = false
})

watch([modelPick, modelKeyword], ([pick, key]) => {
  if (String(pick || '').trim() || String(key || '').trim()) versionsOpen.value = true
})

function revealVersions() {
  versionsOpen.value = true
  nextTick(() => {
    versionsCard.value?.scrollIntoView({ behavior: 'smooth', block: 'nearest' })
  })
}

function alignState(name) {
  const n = String(name || '').trim()
  if (!n) return ''
  if (liveModels.value.includes(n)) return 'live'
  if (routeNames.value.includes(n)) return 'down'
  return 'missing'
}

function formatMoney(v) {
  const n = Number(v)
  if (Number.isFinite(n)) return n.toFixed(4)
  return String(v || '0.0000')
}

function formatTime(iso) {
  if (!iso) return ''
  const d = new Date(iso)
  if (Number.isNaN(d.getTime())) return iso
  const pad = (n) => String(n).padStart(2, '0')
  return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())} ${pad(d.getHours())}:${pad(d.getMinutes())}`
}

function statusLabel(status) {
  if (status === 'published') return '已发布'
  if (status === 'retired') return '已停售'
  return '草稿'
}

function statusTone(status) {
  if (status === 'published') return 'tone-available'
  return 'off'
}

function onPickModel() {
  if (modelPick.value) modelKeyword.value = ''
}

function setKind(kind) {
  if (form.id || form.kind === kind) return
  if (kind === 'resource' && tab.value === 'contract') return
  form.kind = kind
  if (kind === 'token') {
    form.sku_code = ''
    form.unit_price = ''
    form.bill_unit = 'gpu_second'
  } else {
    form.public_model = ''
    form.input_price = ''
    form.output_price = ''
    form.tenant_id = ''
    clearRules()
  }
}

function clearRules() {
  form.cache_read = ''
  form.cache_write = ''
  form.reasoning = ''
  form.tool_call = ''
  form.windows = []
  form.tiers = []
}

function parseRules(raw) {
  if (!raw) return null
  if (typeof raw === 'string') {
    try { return JSON.parse(raw) } catch { return null }
  }
  return raw
}

function meterLabel(meter) {
  return {
    input: '输入',
    output: '输出',
    cache_read: '缓存读',
    cache_write: '缓存写',
    reasoning: '推理',
    tool_call: '工具调用',
  }[meter] || meter || '—'
}

function shownCountPrice(stored) {
  const n = Number(stored)
  if (!Number.isFinite(n)) return ''
  return String(stored)
}

function applyRules(raw) {
  clearRules()
  const doc = parseRules(raw)
  if (!doc) return
  for (const w of doc.time_windows || []) {
    form.windows.push({
      days: w.days || '',
      start: w.start || '',
      end: w.end || '',
      coef: w.coef == null ? '' : String(w.coef),
    })
  }
  for (const t of doc.tiers || []) {
    form.tiers.push({
      upto: t.upto_tokens == null ? '' : String(t.upto_tokens),
      coef: t.coef == null ? '' : String(t.coef),
    })
  }
  const meters = doc.meters || {}
  if (meters.cache_read) form.cache_read = toMillionPrice(meters.cache_read.price)
  if (meters.cache_write) form.cache_write = toMillionPrice(meters.cache_write.price)
  if (meters.reasoning) form.reasoning = toMillionPrice(meters.reasoning.price)
  if (meters.tool_call) form.tool_call = shownCountPrice(meters.tool_call.price)
}

function ruleHint(item) {
  const doc = parseRules(item?.rules)
  if (!doc) return ''
  const bits = []
  if ((doc.time_windows || []).length) bits.push(`峰谷 ${(doc.time_windows || []).length} 段`)
  if ((doc.tiers || []).length) bits.push(`阶梯 ${(doc.tiers || []).length} 档`)
  const names = Object.keys(doc.meters || {}).map(meterLabel)
  if (names.length) bits.push(names.join('、'))
  return bits.join(' · ')
}

function tenantName(id) {
  const hit = tenants.value.find((t) => Number(t.id) === Number(id))
  return hit?.name ? ` · ${hit.name}` : ''
}

function buildRules() {
  const windows = []
  for (const w of form.windows) {
    const days = String(w.days || '').trim()
    const start = String(w.start || '').trim()
    const end = String(w.end || '').trim()
    const coef = String(w.coef || '').trim()
    if (!days && !start && !end && !coef) continue
    if (!days || !start || !end || !coef) throw new Error('峰谷时段要填星期、起止和系数')
    windows.push({ days, start, end, coef })
  }
  const tiers = []
  form.tiers.forEach((t, i) => {
    const upto = String(t.upto || '').trim()
    const coef = String(t.coef || '').trim()
    if (!upto && !coef) return
    if (!coef) throw new Error('阶梯要填系数')
    const last = i === form.tiers.length - 1
    if (!upto && !last) throw new Error('只有最后一档可以不填上限')
    if (upto && !/^\d+$/.test(upto)) throw new Error('阶梯上限要是整数 tokens')
    tiers.push({ upto_tokens: upto ? Number(upto) : null, coef })
  })
  if (tiers.length && tiers[tiers.length - 1].upto_tokens != null) {
    throw new Error('最后一档上限留空，表示没有上限')
  }
  const meters = {}
  const addToken = (key, raw) => {
    const s = String(raw || '').trim()
    if (!s) return
    meters[key] = { price: fromMillionPrice(s) }
  }
  addToken('cache_read', form.cache_read)
  addToken('cache_write', form.cache_write)
  addToken('reasoning', form.reasoning)
  const tool = String(form.tool_call || '').trim()
  if (tool) {
    const n = Number(tool)
    if (!Number.isFinite(n) || n < 0) throw new Error('工具调用单价无效')
    meters.tool_call = { price: n.toFixed(8), unit: 'count' }
  }
  if (!windows.length && !tiers.length && !Object.keys(meters).length) return null
  const rules = {}
  if (windows.length) rules.time_windows = windows
  if (tiers.length) rules.tiers = tiers
  if (Object.keys(meters).length) rules.meters = meters
  return rules
}

function toRFC3339(local) {
  const s = String(local || '').trim()
  if (!s) return ''
  const d = new Date(s)
  if (Number.isNaN(d.getTime())) return ''
  return d.toISOString()
}

function onSkuChange() {
  const sku = findSku(form.sku_code)
  if (!sku) return
  form.bill_unit = sku.bill_unit || defaultBillUnit(sku.resource_type, sku.billing_mode)
}

function fillForm(item, id) {
  const kind = item ? detectKind(item) : 'token'
  Object.assign(form, {
    id: id ?? null,
    kind,
    public_model: item?.public_model || (kind === 'token' ? modelPick.value : '') || '',
    sku_code: item?.sku_code || '',
    currency: item?.currency || 'CNY',
    tenant_id: item?.tenant_id ? String(item.tenant_id) : '',
    input_price: item ? toMillionPrice(item.input_price) : '',
    output_price: item ? toMillionPrice(item.output_price) : '',
    unit_price: item?.unit_price ? formatMoney(item.unit_price) : '',
    bill_unit: item ? unitForItem(item) : 'gpu_second',
  })
  if (kind === 'token') applyRules(item?.rules)
  else clearRules()
}

async function loadLookups() {
  const live = new Set()
  const routes = new Set()
  try {
    const data = await api.listRoutes()
    for (const row of data.items || []) {
      const name = String(row.public_model || '').trim()
      if (!name) continue
      routes.add(name)
      if (row.status === 'enabled' && row.channel_status === 'enabled') live.add(name)
    }
  } catch {
    /* price.read 不一定有 route.read，下面用已有价格名兜底 */
  }
  const sortNames = (set) => [...set].sort((a, b) => a.localeCompare(b))
  liveModels.value = sortNames(live)
  routeNames.value = sortNames(routes)
  mappedModels.value = sortNames(routes)
  try {
    const data = await api.listSKUs()
    skus.value = data.items || []
  } catch {
    skus.value = []
  }
}

async function load() {
  error.value = ''
  const [all, cur] = await Promise.all([
    api.listPrices(),
    api.listPrices('current=1'),
  ])
  items.value = all.items || []
  current.value = cur.items || []
  const extra = new Set(mappedModels.value)
  for (const row of [...items.value, ...current.value]) {
    const name = String(row.public_model || '').trim()
    if (name) extra.add(name)
  }
  mappedModels.value = [...extra].sort((a, b) => a.localeCompare(b))
}

function startCreate() {
  notice.value = ''
  fillForm(null, null)
  editing.value = true
}

function startEdit(item) {
  notice.value = ''
  fillForm(item, item.id)
  editing.value = true
}

function startFrom(item) {
  notice.value = '基于当前价新建草稿。发布后才会替换生效版本，历史价保留。'
  fillForm(item, null)
  editing.value = true
}

async function save() {
  saving.value = true
  error.value = ''
  try {
    if (form.kind === 'resource') {
      const sku = form.sku_code.trim()
      if (!sku) throw new Error('资源价格请选择或填写 SKU 编码')
      if (!form.unit_price.trim()) throw new Error('请填写资源单价')
    } else if (!form.public_model.trim()) {
      throw new Error('Token 价格请填写对外模型名')
    }
    const token = form.kind === 'token'
    if (token && tab.value === 'contract' && !(Number(form.tenant_id) > 0)) {
      throw new Error('合同价要选择租户')
    }
    const rules = token ? buildRules() : null
    const body = {
      public_model: form.kind === 'resource' ? form.sku_code.trim() : form.public_model.trim(),
      sku_code: form.sku_code.trim(),
      currency: form.currency.trim() || 'CNY',
      input_price: token ? fromMillionPrice(form.input_price) : '0',
      output_price: token ? fromMillionPrice(form.output_price) : '0',
      unit_price: form.kind === 'resource' ? form.unit_price.trim() : '',
      tenant_id: token && tab.value === 'contract' ? Number(form.tenant_id) : 0,
      rules,
    }
    if (form.id) await api.updatePrice(form.id, body)
    else await api.createPrice(body)
    editing.value = false
    notice.value = '草稿已保存。发布后 Freeze / Charge 才会用到它。'
    await load()
    revealVersions()
  } catch (e) {
    error.value = e.message
  } finally {
    saving.value = false
  }
}

async function publish(item) {
  error.value = ''
  notice.value = ''
  try {
    await api.publishPrice(item.id, { effective_from: new Date().toISOString() })
    notice.value = `${item.public_model} v${item.version} 已发布并立即生效。`
    await load()
    revealVersions()
  } catch (e) {
    error.value = e.message
  }
}

async function removeDraft(item) {
  if (!confirm(`删除草稿「${item.public_model} v${item.version}」？已发布的价格不能删。`)) return
  error.value = ''
  notice.value = ''
  try {
    await api.deletePrice(item.id)
    notice.value = '草稿已删除'
    await load()
  } catch (e) {
    error.value = e.message
  }
}

async function retire(item) {
  if (!confirm(`停售「${item.public_model}」当前生效价？网关将无法 Freeze，历史版本和已发生的扣费都保留。`)) return
  error.value = ''
  notice.value = ''
  try {
    await api.retirePrice(item.id)
    notice.value = `${item.public_model} 已停售。全部版本里可以重新开售，或再发一个新版本。`
    await load()
    revealVersions()
  } catch (e) {
    error.value = e.message
  }
}

async function restore(item) {
  error.value = ''
  notice.value = ''
  try {
    await api.restorePrice(item.id)
    notice.value = `${item.public_model} v${item.version} 已重新开售。`
    await load()
    revealVersions()
  } catch (e) {
    error.value = e.message
  }
}

async function openFX() {
  tab.value = 'fx'
  error.value = ''
  try {
    rates.value = (await api.listFX()).items || []
  } catch (e) {
    error.value = e.message
  }
}

async function saveFX() {
  saving.value = true
  error.value = ''
  notice.value = ''
  try {
    const at = toRFC3339(fx.effective_from)
    if (!at) throw new Error('请填写汇率生效时间')
    await api.createFX({
      from_ccy: fx.from_ccy.trim(),
      to_ccy: fx.to_ccy.trim(),
      rate: String(fx.rate).trim(),
      effective_from: at,
      source: fx.source.trim(),
    })
    fx.rate = ''
    notice.value = '汇率已追加。历史行不能改。'
    rates.value = (await api.listFX()).items || []
  } catch (e) {
    error.value = e.message
  } finally {
    saving.value = false
  }
}

function numField(v) {
  const s = String(v ?? '').trim()
  if (!s) return 0
  if (!/^\d+$/.test(s)) throw new Error('用量和已结算 tokens 要填非负整数')
  return Number(s)
}

async function runQuote() {
  quoting.value = true
  error.value = ''
  notice.value = ''
  quoteResult.value = null
  try {
    const body = {
      public_model: quote.public_model.trim(),
      tenant_id: Number(quote.tenant_id) || 0,
      price_plan_id: Number(quote.price_plan_id) || 0,
      prompt_tokens: numField(quote.prompt_tokens),
      completion_tokens: numField(quote.completion_tokens),
      cache_read_tokens: numField(quote.cache_read_tokens),
      cache_write_tokens: numField(quote.cache_write_tokens),
      reasoning_tokens: numField(quote.reasoning_tokens),
      tool_call_count: numField(quote.tool_call_count),
      period_settled_tokens: numField(quote.period_settled_tokens),
    }
    const at = toRFC3339(quote.occurred_at)
    if (at) body.occurred_at = at
    if (!body.public_model && !body.price_plan_id) throw new Error('试算要填对外模型或价格 ID')
    quoteResult.value = await api.quotePrice(body)
  } catch (e) {
    error.value = e.message
  } finally {
    quoting.value = false
  }
}

onMounted(async () => {
  try {
    if (portal.value) {
      effective.value = (await api.effectivePrices()).items || []
      return
    }
    await loadLookups()
    await load()
    if (canPickTenant.value) {
      try { tenants.value = (await api.listTenants()).items || [] } catch { tenants.value = [] }
    }
  } catch (e) {
    error.value = e.message
  }
})
</script>

<style scoped>
.versions-fold:not(.open) {
  padding-bottom: 1.15rem;
}
.versions-heading {
  margin: 0;
  width: 100%;
}
.versions-heading::after {
  content: none;
}
.versions-toggle {
  display: flex;
  align-items: center;
  gap: 0.65rem;
  flex: 1;
  min-width: 0;
  width: 100%;
  margin: 0;
  padding: 0.2rem 0.35rem;
  border: 0;
  border-radius: 0.7rem;
  background: transparent;
  color: inherit;
  font: inherit;
  cursor: pointer;
  text-align: left;
}
.versions-toggle:hover {
  background: rgba(23, 25, 30, 0.045);
}
.versions-title {
  flex-shrink: 0;
}
.versions-rule {
  flex: 1;
  min-width: 1.25rem;
  height: 1px;
  background: linear-gradient(90deg, var(--line), transparent);
}
.versions-summary,
.versions-action {
  flex-shrink: 0;
  font-style: normal;
  font-weight: 550;
  letter-spacing: 0;
  color: var(--muted);
  font-size: 0.75rem;
}
.versions-action {
  color: var(--accent);
}
.versions-toggle .badge {
  flex-shrink: 0;
  font-style: normal;
  letter-spacing: 0;
}
.fold-chevron {
  width: 0.45rem;
  height: 0.45rem;
  border-right: 2px solid currentColor;
  border-bottom: 2px solid currentColor;
  transform: rotate(-45deg);
  transition: transform 0.35s var(--ease);
  margin-right: 0.15rem;
  flex-shrink: 0;
  opacity: 0.7;
}
.versions-fold.open .fold-chevron {
  transform: rotate(45deg);
}
.versions-panel {
  display: grid;
  grid-template-rows: 0fr;
  transition: grid-template-rows 0.35s var(--ease);
}
.versions-fold.open .versions-panel {
  grid-template-rows: 1fr;
}
.versions-panel-inner {
  overflow: hidden;
  min-height: 0;
}
.versions-fold.open .versions-panel-inner {
  padding-top: 0.85rem;
}
@media (prefers-reduced-motion: reduce) {
  .versions-panel,
  .fold-chevron {
    transition: none;
  }
}
</style>
