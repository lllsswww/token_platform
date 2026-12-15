<template>
  <section class="card tenant-page">
    <DataTable
      :columns="columns"
      v-bind="list.bind"
      row-key="id"
      search-placeholder="搜索客户名称或编号"
      empty-text="还没有客户"
      @page="list.goPage"
      @sort="list.sortBy"
      @search="list.search"
      @retry="list.reload"
    >
      <template #toolbar>
        <button v-if="canCreate" class="btn" type="button" @click="startCreate">新建客户</button>
        <CsvExportButton filename="租户" :columns="exportColumns" :rows="list.items" :fetch-page="list.fetchRange" async-kind="tenant" :export-filters="exportFilters" />
      </template>

      <template #cell-name="{ row: item }">
        <button class="tn-name" type="button" @click="openDetail(item)">
          <strong>{{ item.name || '未命名' }}</strong>
          <span class="muted tiny mono">#{{ item.id }}</span>
        </button>
      </template>
      <template #cell-kind="{ row: item }">
        <div class="tn-tags">
          <span class="badge" :class="item.kind === 'personal' ? 'tone-available' : 'kind-org'">{{ kindLabel(item.kind) }}</span>
          <span class="badge" :class="kycClass(item.kyc_status)">{{ kycLabel(item.kyc_status) }}</span>
          <span v-if="!item.opened" class="badge" :class="openClass(item)">{{ openLabel(item) }}</span>
        </div>
      </template>
      <template #cell-status="{ row: item }">
        <span class="badge" :class="statusClass(item)">{{ statusLabel(item) }}</span>
      </template>
      <template #cell-owner="{ row: item }">
        <div v-if="item.owner" class="tn-person">
          <strong>{{ item.owner.display_name || item.owner.name }}</strong>
          <span class="muted tiny">{{ ownerContact(item.owner) }}</span>
        </div>
        <span v-else class="muted">未绑定</span>
      </template>
      <template #cell-billing="{ row: item }">
        <div class="tn-bill">
          <span class="badge" :class="item.billing_mode === 'postpay' ? 'warn' : 'on'">{{ modeLabel(item.billing_mode) }}</span>
          <span class="muted tiny ccy-inline">
            <FlagMark :code="currencyMeta(item.settlement_currency).flag" />
            {{ currencyMeta(item.settlement_currency).value }}
          </span>
        </div>
      </template>
      <template #cell-actions="{ row: item }">
        <div class="tn-actions">
          <button class="btn link" type="button" @click="openDetail(item)">详情</button>
          <button v-if="canWrite && !item.login_ready" class="btn link" type="button" @click="startOwner(item)">补主账号</button>
          <button v-if="canWrite && item.login_ready && !item.account_ready" class="btn link" type="button" @click="repairAccount(item)">补计费账户</button>
          <button v-if="canWrite && admitted(item)" class="btn link" type="button" @click="suspend(item)">停用</button>
          <button v-if="canWrite" class="btn link is-delete" type="button" @click="removeTenant(item)">删除</button>
        </div>
      </template>
    </DataTable>

    <FormModal
      :open="!!detail"
      :title="detail?.name || '未命名'"
      :subtitle="detail ? '客户 #' + detail.id : ''"
      label="客户详情"
      :guard="false"
      wide
      @close="detail = null"
    >
      <template v-if="detail">
        <div class="tn-tags">
          <span class="badge" :class="statusClass(detail)">{{ statusLabel(detail) }}</span>
          <span class="badge" :class="detail.kind === 'personal' ? 'tone-available' : 'kind-org'">{{ kindLabel(detail.kind) }}</span>
          <span class="badge" :class="kycClass(detail.kyc_status)">{{ kycLabel(detail.kyc_status) }}</span>
          <span class="badge" :class="openClass(detail)">{{ openLabel(detail) }}</span>
          <span class="badge" :class="detail.billing_mode === 'postpay' ? 'warn' : 'on'">{{ modeLabel(detail.billing_mode) }}</span>
        </div>
        <p class="muted tiny">{{ pathHint(detail) }}</p>
        <div class="tn-detail-grid">
          <div>
            <h3 class="tn-section">这一户</h3>
            <dl class="prov-dl">
              <dt>客户名称</dt><dd>{{ detail.name || '—' }}</dd>
              <dt>编号</dt><dd class="mono">#{{ detail.id }}</dd>
              <dt>类型</dt><dd>{{ kindLabel(detail.kind) }}</dd>
              <dt>实名</dt><dd>{{ kycLabel(detail.kyc_status) }}</dd>
              <dt>开通</dt><dd>{{ openLabel(detail) }}</dd>
              <dt>成员</dt><dd>{{ detail.member_count || 0 }} 人</dd>
              <dt>创建时间</dt><dd>{{ dateTimeText(detail.created_at) || '—' }}</dd>
            </dl>
          </div>
          <div>
            <h3 class="tn-section">主账号</h3>
            <dl v-if="detail.owner" class="prov-dl">
              <dt>姓名</dt><dd>{{ detail.owner.display_name || detail.owner.name || '—' }}</dd>
              <dt>手机</dt><dd class="mono">{{ detail.owner.phone || '—' }}</dd>
              <dt>邮箱</dt><dd>{{ detail.owner.email || '—' }}</dd>
              <dt>登录名</dt><dd class="mono">{{ detail.owner.name || '—' }}</dd>
            </dl>
            <p v-else class="muted tiny">还没有主账号。补上之后这一户才算客户。</p>
          </div>
          <div class="is-span">
            <h3 class="tn-section">计费</h3>
            <dl class="prov-dl">
              <dt>计费模式</dt><dd>{{ modeLabel(detail.billing_mode) }}</dd>
              <template v-if="canAccount">
                <template v-if="account">
                  <dt>可用余额</dt><dd class="mono">{{ moneyText(account.spendable) }} {{ account.currency }}</dd>
                  <dt>账户余额</dt><dd class="mono">{{ moneyText(account.available_credit) }} {{ account.currency }}</dd>
                  <dt>冻结</dt><dd class="mono">{{ moneyText(account.frozen_credit) }} {{ account.currency }}</dd>
                </template>
                <template v-else-if="accountState === 'empty'">
                  <dt>账户</dt><dd>还没有计费账户</dd>
                </template>
                <template v-else-if="accountState === 'error'">
                  <dt>账户</dt><dd>余额暂时读不到</dd>
                </template>
              </template>
              <dt>币种</dt>
              <dd class="ccy-inline">
                <FlagMark :code="currencyMeta(detail.settlement_currency).flag" />
                {{ currencyMeta(detail.settlement_currency).value }}
              </dd>
              <dt>出账周期</dt><dd>{{ cycleLabel(detail.billing_cycle) }}</dd>
              <dt>计量窗口</dt><dd>{{ windowLabel(detail.metering_window) }}</dd>
              <dt>宽限天数</dt><dd>{{ detail.grace_days == null ? '用全局' : detail.grace_days + ' 天' }}</dd>
              <dt>宽限截止</dt><dd>{{ formatUntil(detail.grace_until) }}</dd>
              <dt>失败调用</dt><dd>{{ failLabel(detail.fail_charge_policy) }}</dd>
            </dl>
          </div>
        </div>
        <div v-if="memberView && memberView.id === detail.id" class="tn-members">
          <p v-if="memberError" class="muted tiny">{{ memberError }}</p>
          <table v-else class="data">
            <thead><tr><th>姓名</th><th>角色</th><th>手机</th><th>邮箱</th><th>状态</th></tr></thead>
            <tbody>
              <tr v-for="m in memberRows" :key="m.user_id">
                <td>{{ m.display_name || '—' }}</td>
                <td>{{ roleText(m.role_code) }}</td>
                <td class="mono">{{ m.phone || '—' }}</td>
                <td>{{ m.email || '—' }}</td>
                <td>{{ m.status === 'active' ? '启用' : m.status }}</td>
              </tr>
              <tr v-if="!memberRows.length"><td colspan="5" class="muted">还没有登录身份</td></tr>
            </tbody>
          </table>
          <p class="muted tiny">子账号的用量和账单记在这一户，不另开客户。</p>
        </div>
      </template>
      <template v-if="detail && (canWrite || canBilling || canMembers)" #footer>
        <div class="tn-actions tn-detail-actions">
          <button v-if="canWrite && !detail.login_ready" class="btn secondary btn-sm" type="button" @click="startOwner(detail)">补主账号</button>
          <button v-if="canWrite && detail.login_ready && !detail.account_ready" class="btn secondary btn-sm" type="button" @click="repairAccount(detail)">补计费账户</button>
          <button v-if="canWrite" class="btn secondary btn-sm" type="button" @click="startEdit(detail)">编辑资料</button>
          <button v-if="canBilling" class="btn secondary btn-sm" type="button" @click="startBilling(detail)">计费</button>
          <button v-if="canMembers" class="btn secondary btn-sm" type="button" @click="showMembers(detail)">{{ memberView && memberView.id === detail.id ? '刷新成员' : '成员' }}</button>
          <button v-if="canWrite && admitted(detail)" class="btn secondary btn-sm" type="button" @click="suspend(detail)">停用</button>
          <button v-if="canWrite" class="btn secondary btn-sm is-delete" type="button" @click="removeTenant(detail)">删除</button>
        </div>
      </template>
    </FormModal>

    <FormModal
      ref="customerModal"
      :open="editing"
      :title="form.id ? '编辑客户' : '新建客户'"
      :subtitle="form.id ? '这里改的是这一户的名称和结算方式。停用后这一户不再出现在列表里。' : '同时建立主账号和计费账户。子账号不在这里开。'"
      label="客户资料"
      wide
      :dirty="customerDirty"
      :resumed="formResumed"
      :secret-note="!form.id"
      @close="onCustomerClose"
      @draft="onCustomerDraft"
      @stay="leave.stay"
    >
      <form id="tenant-customer-form" @submit.prevent="save">
        <div class="grid2">
          <div>
            <label>{{ nameLabel }}</label>
            <input v-model="form.name" required :placeholder="form.kind === 'personal' ? '门户和账单上的名称' : '企业名称，认证通过后可改为公司名'" />
            <p v-if="!form.id && form.kind === 'personal'" class="muted tiny">个人客户的名称就是注册名。登录用手机号，不能创建子账号。</p>
            <p v-else-if="!form.id" class="muted tiny">这是这一户的名称。主账号姓名是登录的人。子账号费用记在这一户。</p>
            <p v-else-if="form.kind === 'personal'" class="muted tiny">保存后，门户上这一户的名称一起改。</p>
          </div>
          <template v-if="!form.id">
            <div>
              <label>类型</label>
              <select v-model="form.kind">
                <option value="personal">个人（散户）</option>
                <option value="enterprise">企业（主账号）</option>
              </select>
              <p class="muted tiny">个人用门户手机号登录。企业主账号可用手机号或邮箱登录。子账号不在这里开，由主账号在门户邀请。</p>
            </div>
            <div v-if="form.kind !== 'personal'">
              <label>主账号姓名</label>
              <input v-model="form.display_name" required placeholder="登录后显示的人名" />
            </div>
            <div>
              <label>手机号{{ form.kind === 'personal' ? '' : '（与邮箱至少填一个）' }}</label>
              <input v-model="form.phone" type="tel" placeholder="11 位手机号" />
            </div>
            <div>
              <label>邮箱{{ form.kind === 'enterprise' ? '（与手机号至少填一个）' : '（可选）' }}</label>
              <input v-model="form.email" type="email" placeholder="name@example.com" />
            </div>
            <div>
              <label>初始密码</label>
              <input v-model="form.password" type="password" autocomplete="new-password" required placeholder="至少 6 位" />
              <p class="muted tiny">请把这个密码交给客户。客户从门户登录后必须先修改。</p>
            </div>
          </template>
          <div>
            <label>出账周期</label>
            <select v-model="form.billing_cycle">
              <option v-for="c in billingCycles" :key="c.value" :value="c.value">{{ c.label }}</option>
            </select>
            <p class="muted tiny">{{ cycleHint(form.billing_cycle) }} 已出账单按当时账期保留。按时、按分只做用量汇总，不会每分钟出账单。</p>
          </div>
          <div>
            <label>计量窗口</label>
            <select v-model="form.metering_window">
              <option v-for="c in meteringWindows" :key="c.value" :value="c.value">{{ c.label }}</option>
            </select>
            <p class="muted tiny">{{ windowHint(form.metering_window) }}</p>
          </div>
          <div>
            <label>结算币种</label>
            <SearchSelect
              v-model="form.settlement_currency"
              :options="currencyOptions"
              placeholder="选择结算币种"
              search-placeholder="搜索币种、国家或代码"
              required
            />
          </div>
        </div>
      </form>
      <template #footer="{ requestClose }">
        <button class="btn secondary" type="button" @click="requestClose">取消</button>
        <button class="btn" type="submit" form="tenant-customer-form" :disabled="saving">保存</button>
      </template>
    </FormModal>

    <FormModal
      ref="ownerModal"
      :open="!!ownerEdit"
      title="补主账号"
      :subtitle="ownerEdit ? '为「' + ownerEdit.name + '」补上登录的人。个人客户填的姓名会成为这一户的名称，并需要手机号。企业客户手机号或邮箱至少填一个。' : ''"
      label="补主账号"
      wide
      :dirty="ownerDirty"
      :resumed="formResumed"
      secret-note
      @close="onOwnerClose"
      @draft="onOwnerDraft"
      @stay="leave.stay"
    >
      <form id="tenant-owner-form" @submit.prevent="saveOwner">
        <div class="grid2">
          <div>
            <label>主账号姓名</label>
            <input v-model="ownerForm.display_name" required />
          </div>
          <div>
            <label>手机号</label>
            <input v-model="ownerForm.phone" type="tel" placeholder="11 位手机号" />
          </div>
          <div>
            <label>邮箱</label>
            <input v-model="ownerForm.email" type="email" placeholder="name@example.com" />
          </div>
          <div>
            <label>初始密码</label>
            <input v-model="ownerForm.password" type="password" autocomplete="new-password" required placeholder="至少 6 位" />
          </div>
        </div>
      </form>
      <template #footer="{ requestClose }">
        <button class="btn secondary" type="button" @click="requestClose">取消</button>
        <button class="btn" type="submit" form="tenant-owner-form" :disabled="saving">保存主账号</button>
      </template>
    </FormModal>

    <FormModal
      ref="billingModal"
      :open="billingEdit"
      title="计费"
      subtitle="只改这一户怎么扣费。成功调用仍按实际用量多退少补。"
      label="计费"
      wide
      :dirty="billingDirty"
      :resumed="formResumed"
      @close="onBillingClose"
      @draft="onBillingDraft"
      @stay="leave.stay"
    >
      <form id="tenant-billing-form" @submit.prevent="saveBilling">
        <div class="grid2">
          <div>
            <label>计费模式</label>
            <select v-model="billingForm.billing_mode">
              <option value="prepaid">预付</option>
              <option value="postpay">后付费</option>
            </select>
          </div>
          <div>
            <label>宽限天数（可空，空则用全局）</label>
            <input v-model="billingForm.grace_days" type="number" min="0" placeholder="默认全局" />
          </div>
          <div>
            <label>失败调用</label>
            <select v-model="billingForm.fail_charge_policy">
              <option value="waive">全额免计费，释放预冻结</option>
              <option value="input_only">只收输入 Token，输出不计</option>
            </select>
          </div>
        </div>
        <p class="muted tiny" style="margin-top:10px;">失败策略只影响非 2xx：默认不计费；只收输入时，预冻结里多出来的额度会退回。</p>
      </form>
      <template #footer="{ requestClose }">
        <button class="btn secondary" type="button" @click="requestClose">取消</button>
        <button class="btn" type="submit" form="tenant-billing-form" :disabled="saving">保存计费</button>
      </template>
    </FormModal>

    <DraftDock :drafts="formDrafts" :hidden="anyOpen" @open="resumeDraft" @drop="dropDraft" />
  </section>
</template>

<script setup>
import { computed, onMounted, reactive, ref, watch } from 'vue'
import { onBeforeRouteLeave, useRoute, useRouter } from 'vue-router'
import { api } from '../api'
import { hasCap, session } from '../auth'
import { portalRoleLabel } from '../role-hints'
import SearchSelect from '../components/SearchSelect.vue'
import FlagMark from '../components/FlagMark.vue'
import CsvExportButton from '../components/CsvExportButton.vue'
import DataTable from '../components/DataTable.vue'
import FormModal from '../components/FormModal.vue'
import DraftDock from '../components/DraftDock.vue'
import { usePagedList } from '../composables/usePagedList'
import { dateTimeText } from '../export-range'
import { CURRENCY_OPTIONS, currencyMeta } from '../currency-options'
import { BILLING_CYCLES, METERING_WINDOWS, cycleHint, cycleLabel, windowHint, windowLabel } from '../billing-cycle'
import { useConfirm } from '../composables/useConfirm'
import { useToast } from '../composables/useToast'
import { splitDraftSlot, useDraftSession, useLeaveGuard } from '../composables/formDraft'

const { ask: askConfirm } = useConfirm()
const toast = useToast()

const currencyOptions = CURRENCY_OPTIONS
const billingCycles = BILLING_CYCLES
const meteringWindows = METERING_WINDOWS

// server-paged list; sortable keys are the backend whitelist (id, name, status, created_at)
// 停用即从这一页消失。omit_closed 只作用于本页和它的导出，下拉选择仍能选到已停用客户。
const list = usePagedList((params) => api.listTenants(params), { filters: { omit_closed: '1' } })
// /tenants?q=<name> (the Ctrl+K quick search) opens the list already searched
const route = useRoute()
const router = useRouter()
const queryText = () => (typeof route?.query?.q === 'string' ? route.query.q.trim() : '')
watch(() => route?.query?.q, () => {
  if (list.loaded) list.search(queryText())
})
const sessionDraft = useDraftSession('tenants')
const formDrafts = sessionDraft.book.drafts
const formResumed = sessionDraft.resumed
const leave = useLeaveGuard()
const customerModal = ref(null)
const ownerModal = ref(null)
const billingModal = ref(null)
const editing = ref(false)
const billingEdit = ref(false)
const ownerEdit = ref(null)
const detail = ref(null)
const memberView = ref(null)
const memberRows = ref([])
const memberError = ref('')
const saving = ref(false)
const canWrite = computed(() => hasCap('tenant.write'))
const canBilling = computed(() => hasCap('tenant.billing.write'))
const canMembers = computed(() => hasCap('member.read'))
const canAccount = computed(() => hasCap('account.read'))
const account = ref(null)
const accountState = ref('')
let accountSeq = 0
const canCreate = computed(() => canWrite.value && session.data_scope?.type !== 'tenant')
const columns = computed(() => [
  { key: 'name', title: '客户', sortable: true },
  { key: 'kind', title: '类型' },
  { key: 'status', title: '状态', sortable: true },
  { key: 'owner', title: '主账号' },
  { key: 'billing', title: '计费' },
  ...(canWrite.value || canBilling.value || canMembers.value ? [{ key: 'actions', title: '操作' }] : []),
])
const emptyOwner = () => ({ display_name: '', email: '', phone: '', password: '' })
const form = reactive({ id: null, name: '', kind: 'personal', billing_cycle: 'monthly', metering_window: 'hourly', settlement_currency: 'CNY', ...emptyOwner() })
const ownerForm = reactive(emptyOwner())
const billingForm = reactive({ id: null, name: '', billing_mode: 'prepaid', grace_days: '', fail_charge_policy: 'waive' })
const anyOpen = computed(() => !!(detail.value || editing.value || ownerEdit.value || billingEdit.value))

function customerPayload() {
  return {
    id: form.id,
    name: form.name,
    kind: form.kind,
    billing_cycle: form.billing_cycle,
    metering_window: form.metering_window,
    settlement_currency: form.settlement_currency,
    display_name: form.display_name,
    email: form.email,
    phone: form.phone,
    password: form.password,
  }
}

function ownerPayload() {
  return {
    tenantId: ownerEdit.value?.id,
    tenantName: ownerEdit.value?.name || '',
    display_name: ownerForm.display_name,
    email: ownerForm.email,
    phone: ownerForm.phone,
    password: ownerForm.password,
  }
}

function billingPayload() {
  return {
    id: billingForm.id,
    name: billingForm.name || '',
    billing_mode: billingForm.billing_mode,
    grace_days: billingForm.grace_days,
    fail_charge_policy: billingForm.fail_charge_policy,
  }
}

const customerDirty = computed(() => editing.value && sessionDraft.dirty(customerPayload()))
const ownerDirty = computed(() => !!ownerEdit.value && sessionDraft.dirty(ownerPayload()))
const billingDirty = computed(() => billingEdit.value && sessionDraft.dirty(billingPayload()))

function customerSlot() {
  return form.id ? `customer:${form.id}` : 'customer:new'
}

function requestLeave(action) {
  if (editing.value && customerDirty.value) {
    leave.requestLeave(true, () => customerModal.value?.requestClose(), action)
    return
  }
  if (ownerEdit.value && ownerDirty.value) {
    leave.requestLeave(true, () => ownerModal.value?.requestClose(), action)
    return
  }
  if (billingEdit.value && billingDirty.value) {
    leave.requestLeave(true, () => billingModal.value?.requestClose(), action)
    return
  }
  action()
}

onBeforeRouteLeave((to) => {
  if (!(customerDirty.value || ownerDirty.value || billingDirty.value)) return true
  requestLeave(() => router.push(to.fullPath))
  return false
})

function blankCustomer() {
  Object.assign(form, { id: null, name: '', kind: 'personal', billing_cycle: 'monthly', metering_window: 'hourly', settlement_currency: 'CNY', ...emptyOwner() })
}

function onCustomerClose(reason) {
  if (reason === 'discard') sessionDraft.abandon(customerSlot())
  editing.value = false
  leave.finish()
}

function onCustomerDraft() {
  const ok = sessionDraft.keep(customerSlot(), {
    title: form.id ? '编辑客户' : '新建客户',
    hint: form.name || '未命名',
    payload: customerPayload(),
  })
  if (!ok) {
    toast.error('草稿没有保存下来，请稍后再试')
    leave.stay()
    return
  }
  editing.value = false
  leave.finish()
}

function onOwnerClose(reason) {
  if (reason === 'discard') sessionDraft.abandon(`owner:${ownerEdit.value?.id || ''}`)
  ownerEdit.value = null
  leave.finish()
}

function onOwnerDraft() {
  const ok = sessionDraft.keep(`owner:${ownerEdit.value?.id || ''}`, {
    title: '补主账号',
    hint: ownerEdit.value?.name || ownerForm.display_name || '',
    payload: ownerPayload(),
  })
  if (!ok) {
    toast.error('草稿没有保存下来，请稍后再试')
    leave.stay()
    return
  }
  ownerEdit.value = null
  leave.finish()
}

function onBillingClose(reason) {
  if (reason === 'discard') sessionDraft.abandon(`billing:${billingForm.id || ''}`)
  billingEdit.value = false
  leave.finish()
}

function onBillingDraft() {
  const ok = sessionDraft.keep(`billing:${billingForm.id || ''}`, {
    title: '计费',
    hint: billingForm.name || '',
    payload: billingPayload(),
  })
  if (!ok) {
    toast.error('草稿没有保存下来，请稍后再试')
    leave.stay()
    return
  }
  billingEdit.value = false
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
  closePanels()
  if (kind === 'customer') {
    blankCustomer()
    Object.assign(form, payload, { password: '' })
    sessionDraft.arm(customerPayload(), true)
    editing.value = true
    return
  }
  if (kind === 'owner') {
    Object.assign(ownerForm, emptyOwner(), payload, { password: '' })
    ownerEdit.value = { id: payload.tenantId, name: payload.tenantName || '' }
    sessionDraft.arm(ownerPayload(), true)
    return
  }
  if (kind === 'billing') {
    Object.assign(billingForm, { id: null, billing_mode: 'prepaid', grace_days: '', fail_charge_policy: 'waive' }, payload)
    sessionDraft.arm(billingPayload(), true)
    billingEdit.value = true
  }
}

function admitted(item) {
  return item.status === 'active' || item.status === 'grace_period'
}

function statusLabel(item) {
  if (item.status === 'grace_period') return '宽限'
  if (item.status === 'suspended' || item.status === 'disabled') {
    return item.status_reason === 'arrears' ? '欠费停用' : '停用'
  }
  if (item.status === 'data_retention') return '保留期'
  if (item.status === 'archived') return '已归档'
  return '启用'
}

function statusClass(item) {
  if (item.status === 'active') return 'on'
  if (item.status === 'grace_period') return 'warn'
  return 'off'
}

function modeLabel(m) {
  return m === 'postpay' ? '后付费' : '预付'
}

function kindLabel(kind) {
  return kind === 'personal' ? '个人' : '企业'
}

function kycLabel(status) {
  if (status === 'verified') return '已认证'
  if (status === 'rejected') return '已驳回'
  if (status === 'submitted' || status === 'reviewing') return '审核中'
  return '未认证'
}

function openLabel(item) {
  if (item.opened) return '已开通'
  if (item.login_ready) return '缺计费账户'
  return '未开通登录'
}

function openClass(item) {
  if (item.opened) return 'on'
  if (item.login_ready) return 'warn'
  return 'off'
}

function kycClass(status) {
  if (status === 'verified') return 'on'
  if (status === 'submitted' || status === 'reviewing') return 'warn'
  return 'off'
}

function ownerContact(owner) {
  const parts = [owner?.phone, owner?.email].filter(Boolean)
  return parts.join(' · ') || '未留联系方式'
}

const nameLabel = computed(() => (form.kind === 'personal' ? '客户名称' : '企业名称'))

function pathHint(item) {
  if (item.kind === 'personal') return '个人账号只有这一个主账号，不能创建子账号。企业认证通过后仍是这一户'
  if (item.kyc_status === 'verified') return '企业账号已认证。子账号的费用记在这个账号上'
  return '自助注册得到个人账号，不会直接成为企业。企业认证通过后仍是这一户'
}

function roleText(code) {
  return portalRoleLabel(code) || code || '—'
}

function failLabel(policy) {
  return policy === 'input_only' ? '失败只收输入' : '失败免计费'
}

const exportColumns = [
  { title: 'ID', key: 'id' },
  { title: '客户名称', key: 'name' },
  { title: '类型', get: (r) => kindLabel(r.kind) },
  { title: '实名', get: (r) => kycLabel(r.kyc_status) },
  { title: '开通', get: (r) => openLabel(r) },
  { title: '主账号', get: (r) => r.owner?.display_name || r.owner?.name || '' },
  { title: '手机', get: (r) => r.owner?.phone || '' },
  { title: '邮箱', get: (r) => r.owner?.email || '' },
  { title: '成员数', get: (r) => r.member_count || 0 },
  { title: '状态', get: (r) => statusLabel(r) },
  { title: '宽限截止', get: (r) => (r.grace_until ? formatUntil(r.grace_until) : '') },
  { title: '计费模式', get: (r) => modeLabel(r.billing_mode) },
  { title: '宽限天数', key: 'grace_days' },
  { title: '失败调用', get: (r) => failLabel(r.fail_charge_policy) },
  { title: '出账周期', get: (r) => cycleLabel(r.billing_cycle) },
  { title: '计量窗口', get: (r) => windowLabel(r.metering_window) },
  { title: '币种', get: (r) => currencyMeta(r.settlement_currency).value },
  { title: '创建时间', get: (r) => dateTimeText(r.created_at) },
]

function exportFilters(win) {
  const query = { ...list.params }
  delete query.page
  delete query.page_size
  if (win.from) query.from = win.from
  if (win.to) query.to = win.to
  return query
}

function formatUntil(v) {
  if (!v) return '—'
  const d = new Date(v)
  if (Number.isNaN(d.getTime())) return v
  return d.toLocaleString()
}

function moneyText(v) {
  const n = Number(v)
  if (Number.isFinite(n)) return n.toFixed(4)
  return v || '0.0000'
}

function closePanels() {
  accountSeq += 1
  account.value = null
  accountState.value = ''
  editing.value = false
  billingEdit.value = false
  ownerEdit.value = null
  memberView.value = null
  detail.value = null
}

async function loadAccount(id) {
  const seq = ++accountSeq
  account.value = null
  if (!canAccount.value || !id) {
    accountState.value = ''
    return
  }
  accountState.value = 'loading'
  try {
    const data = await api.listAccounts('tenant_id=' + id)
    if (seq !== accountSeq) return
    account.value = (data.items || [])[0] || null
    accountState.value = account.value ? 'ready' : 'empty'
  } catch {
    if (seq !== accountSeq) return
    accountState.value = 'error'
  }
}

function openDetail(item) {
  requestLeave(() => {
    closePanels()
    detail.value = item
    loadAccount(item.id)
  })
}

async function reloadList() {
  const id = detail.value?.id
  await list.reload()
  if (!id) return
  detail.value = list.items.find((row) => row.id === id) || null
  if (detail.value) loadAccount(detail.value.id)
}

function startCreate() {
  requestLeave(() => {
    closePanels()
    blankCustomer()
    sessionDraft.arm(customerPayload(), false)
    editing.value = true
  })
}

function startEdit(item) {
  requestLeave(() => {
    closePanels()
    Object.assign(form, {
      id: item.id,
      name: item.name,
      kind: item.kind || 'enterprise',
      billing_cycle: item.billing_cycle || 'monthly',
      metering_window: item.metering_window || 'hourly',
      settlement_currency: item.settlement_currency || 'CNY',
      ...emptyOwner(),
    })
    sessionDraft.arm(customerPayload(), false)
    editing.value = true
  })
}

function startOwner(item) {
  requestLeave(() => {
    closePanels()
    Object.assign(ownerForm, emptyOwner())
    ownerEdit.value = item
    sessionDraft.arm(ownerPayload(), false)
  })
}

function startBilling(item) {
  requestLeave(() => {
    closePanels()
    Object.assign(billingForm, {
      id: item.id,
      name: item.name || '',
      billing_mode: item.billing_mode || 'prepaid',
      grace_days: item.grace_days == null ? '' : String(item.grace_days),
      fail_charge_policy: item.fail_charge_policy || 'waive',
    })
    sessionDraft.arm(billingPayload(), false)
    billingEdit.value = true
  })
}

async function save() {
  saving.value = true
  try {
    const body = {
      name: form.name,
      billing_cycle: form.billing_cycle,
      metering_window: form.metering_window,
      settlement_currency: String(form.settlement_currency || 'CNY').trim().toUpperCase(),
    }
    if (form.id) {
      await api.updateTenant(form.id, body)
      toast.success('已保存')
    } else {
      const opened = await api.createTenant({
        ...body,
        kind: form.kind,
        display_name: form.kind === 'personal' ? form.name : form.display_name,
        email: form.email,
        phone: form.phone,
        password: form.password,
      })
      const who = opened?.owner?.phone || opened?.owner?.email || '主账号'
      toast.success(`已开户。请让客户用${who}和刚才的初始密码从客户门户登录，首次登录必须修改。`, { timeout: 0 })
    }
    sessionDraft.settle(customerSlot())
    editing.value = false
    await reloadList()
  } catch (e) {
    toast.error(e)
  } finally {
    saving.value = false
  }
}

async function saveBilling() {
  saving.value = true
  try {
    const body = { billing_mode: billingForm.billing_mode, fail_charge_policy: billingForm.fail_charge_policy || 'waive' }
    if (billingForm.grace_days !== '') body.grace_days = Number(billingForm.grace_days)
    else body.grace_days = null
    await api.updateTenantBilling(billingForm.id, body)
    sessionDraft.settle(`billing:${billingForm.id || ''}`)
    billingEdit.value = false
    toast.success('计费模式已更新')
    await reloadList()
  } catch (e) {
    toast.error(e)
  } finally {
    saving.value = false
  }
}

async function saveOwner() {
  if (!ownerEdit.value) return
  saving.value = true
  try {
    const opened = await api.attachTenantOwner(ownerEdit.value.id, { ...ownerForm })
    const who = opened?.owner?.phone || opened?.owner?.email || '主账号'
    sessionDraft.settle(`owner:${ownerEdit.value.id}`)
    ownerEdit.value = null
    toast.success(`已补主账号。请让客户用${who}和刚才的初始密码从客户门户登录，首次登录必须修改。`, { timeout: 0 })
    await reloadList()
  } catch (e) {
    toast.error(e)
  } finally {
    saving.value = false
  }
}

async function repairAccount(item) {
  try {
    await api.ensureTenantAccount(item.id)
    toast.success('已补计费账户')
    await reloadList()
  } catch (e) {
    toast.error(e)
  }
}

async function showMembers(item) {
  detail.value = item
  memberView.value = item
  memberRows.value = []
  memberError.value = ''
  try {
    const data = await api.listMembers(item.id)
    memberRows.value = data?.items || []
  } catch (e) {
    memberError.value = '成员列表没有加载出来'
    toast.error(e)
  }
}

async function suspend(item) {
  const ok = await askConfirm({
    level: 'caution',
    title: '停用客户',
    message: `停用「${item.name || ('#' + item.id)}」。停用后这一户从列表里消失。`,
    impact: ['其下 Key 立即不可用', '账目和用量仍保留'],
    confirmText: '确认停用',
  })
  if (!ok) return
  try {
    await api.suspendTenant(item.id)
    toast.success('已停用，已从列表移除')
    await reloadList()
  } catch (e) {
    toast.error(e)
  }
}

async function removeTenant(item) {
  const name = item.name || ('#' + item.id)
  const ok = await askConfirm({
    level: 'danger',
    title: '删除客户',
    message: `删除「${name}」。这一户、主账号和计费账户都会去掉，不能恢复。`,
    impact: ['其下 Key 立即失效', '用量、账单和成员一并删除', '还在使用的资源会先释放'],
    expect: name,
    confirmText: '确认删除',
  })
  if (!ok) return
  try {
    await api.deleteTenant(item.id)
    toast.success('已删除')
    await reloadList()
  } catch (e) {
    toast.error(e)
  }
}

onMounted(() => {
  list.q = queryText()
  return list.load()
})
</script>

<style scoped>
.tn-name {
  display: flex;
  flex-direction: column;
  align-items: flex-start;
  gap: 0.08rem;
  margin: 0;
  padding: 0;
  border: 0;
  background: transparent;
  color: inherit;
  font: inherit;
  text-align: left;
  cursor: pointer;
}
.tn-name strong { font-weight: 650; }
.tn-name:hover strong { color: var(--accent); }
.tn-tags { display: flex; flex-wrap: wrap; gap: 0.28rem; align-items: center; }
.tn-person { display: flex; flex-direction: column; gap: 0.08rem; }
.tn-person strong { font-weight: 600; }
.tn-bill { display: flex; align-items: center; gap: 0.4rem; }
.tn-actions { display: flex; flex-wrap: wrap; gap: 0.05rem 0.2rem; }
.tn-actions .is-delete { color: var(--danger); }
.tn-actions .is-delete:hover { background: #fdf4f3; }
.tn-section {
  margin: 1.05rem 0 0.35rem;
  font-size: 0.75rem;
  font-weight: 700;
  letter-spacing: 0.04em;
  color: var(--muted);
}
.tn-detail-actions { margin: 0; justify-content: flex-end; }
.tn-members { margin-top: 0.4rem; }
.badge.kind-org { background: #eef1f6; color: #3c4654; }
</style>
