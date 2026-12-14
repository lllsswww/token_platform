<template>
  <section class="card">
    <div v-if="error" class="alert err">{{ error }}</div>
    <div v-if="notice" class="alert ok">{{ notice }}</div>
    <p v-if="record.reject_reason && !waiting" class="alert err">驳回原因：{{ record.reject_reason }}</p>

    <article v-if="isAdmin && record.status === 'verified'" class="kyc-card">
      <div class="drawer-head">
        <h2>已是企业管理员</h2>
      </div>
      <div class="kyc-grid">
        <div><span>认证状态</span>已认证</div>
        <div><span>企业名称</span>{{ record.company_name || '—' }}</div>
        <div><span>证件号码</span>{{ record.id_number_mask || '—' }}</div>
        <div><span>认证时间</span>{{ formatTime(record.verified_at || record.created_at) }}</div>
      </div>
      <p class="muted tiny">可以创建子账号、邀请成员，并分配权限和额度。</p>
    </article>

    <article v-else-if="waiting" class="kyc-card">
      <div class="drawer-head">
        <h2>{{ record.status === 'rejected' ? '申请被驳回' : '企业管理员申请审核中' }}</h2>
      </div>
      <div class="kyc-grid">
        <div><span>企业名称</span>{{ record.company_name || '—' }}</div>
        <div><span>统一社会信用代码</span>{{ record.id_number_mask || '—' }}</div>
        <div><span>法定代表人</span>{{ record.legal_person || '—' }}</div>
        <div><span>申请人</span>{{ roleText(record.applicant_role) }}</div>
        <div><span>核验方式</span>{{ methodText(record.verify_method) }}</div>
        <div><span>状态</span>{{ statusText(record.status) }}</div>
      </div>
      <p v-if="record.reject_reason" class="alert err">驳回原因：{{ record.reject_reason }}</p>
      <p v-else-if="record.verify_method === 'manual'" class="muted tiny">材料已提交，等待平台人工审核。通过后刷新身份，即可管理子账号和额度。</p>
      <p v-if="record.payment && record.status === 'reviewing' && !payOpen" class="muted tiny">
        请完成对公打款并回填金额。
        <button class="btn link" type="button" @click="payOpen = true">继续填写</button>
      </p>
      <DraftFormModal
        v-if="record.payment && record.status === 'reviewing'"
        :track="payTrack"
        :open="record.payment && record.status === 'reviewing' && payOpen"
        title="确认对公打款"
        subtitle="向页面上的账户打入相同金额，再在此处回填。"
        label="打款"
        :dirty="payDirty"
        :resumed="formResumed"
      >
        <form class="field-stack" @submit.prevent="confirmPay">
          <p>请向以下账户打入页面上的金额，再回填同一金额。</p>
          <div class="kyc-grid">
            <div><span>收款户名</span>{{ record.payment.account_name }}</div>
            <div><span>开户行</span>{{ record.payment.bank }}</div>
            <div><span>账号</span>{{ record.payment.account_no }}</div>
            <div><span>金额</span>{{ record.payment.expected_amount }}</div>
          </div>
          <div>
            <label>回填金额</label>
            <input v-model="paidAmount" required inputmode="decimal" placeholder="例如 0.37" />
          </div>
          <div class="actions" style="margin-top:12px;">
            <button class="btn secondary" type="button" @click="payTrack.askClose()">取消</button>
            <button class="btn" type="submit" :disabled="saving">确认打款</button>
          </div>
        </form>
      </DraftFormModal>
      <div v-if="record.verify_method === 'face' && record.status !== 'rejected'" class="actions">
        <button class="btn secondary" type="button" :disabled="saving" @click="startFace">发起人脸核验</button>
        <p class="muted tiny">人脸核验通道尚未接入。申请会保持审核中，平台仍可人工处理。</p>
      </div>
    </article>

    <article v-else-if="record.status === 'verified' && record.subject !== 'enterprise'" class="kyc-card">
      <div class="drawer-head">
        <h2>已完成个人实名</h2>
      </div>
      <div class="kyc-grid">
        <div><span>认证状态</span>已认证</div>
        <div><span>证件类型</span>{{ record.id_type || '—' }}</div>
        <div><span>证件号码</span>{{ record.id_number_mask || '—' }}</div>
        <div><span>认证时间</span>{{ formatTime(record.verified_at || record.created_at) }}</div>
      </div>
      <p class="muted tiny">如需创建子账号和分配额度，请继续申请企业管理员。</p>
    </article>

    <p v-if="record.subject !== 'enterprise' && (record.status === 'submitted' || record.status === 'reviewing')" class="muted">个人实名已提交，等待审核。</p>

    <p v-if="showEnterpriseForm && !enterpriseOpen" class="muted tiny">
      企业管理员申请未关闭。
      <button class="btn link" type="button" @click="enterpriseOpen = true">继续填写</button>
    </p>
    <DraftFormModal
      v-if="showEnterpriseForm"
      :track="enterpriseTrack"
      :open="showEnterpriseForm && enterpriseOpen"
      :title="isAdmin ? '补交企业证件' : '申请企业管理员'"
      subtitle="提交营业执照等材料；非法定代表人时需上传授权书。"
      label="企业认证"
      :dirty="enterpriseDirty"
      :resumed="formResumed"
    >
      <form class="field-stack" @submit.prevent="submitEnterprise">
        <p v-if="isAdmin" class="muted tiny">主账号已开通。补交证件并通过后，才能后付、提额、对公和开放邮箱域。</p>
        <p v-else class="muted tiny">提交营业执照。不是法定代表人时，还要上传授权书。审核通过后，这个账号成为企业管理员。</p>
        <div>
          <label>企业名称</label>
          <input v-model="form.company_name" required maxlength="128" />
        </div>
        <div>
          <label>统一社会信用代码</label>
          <input v-model="form.credit_code" required maxlength="18" autocomplete="off" placeholder="18 位" />
        </div>
        <div>
          <label>法定代表人</label>
          <input v-model="form.legal_person" required maxlength="64" />
        </div>
        <div>
          <label>申请人身份</label>
          <select v-model="form.applicant_role">
            <option value="legal">法定代表人</option>
            <option value="authorized">被授权人</option>
          </select>
        </div>
        <div>
          <label>营业执照</label>
          <input type="file" accept="image/jpeg,image/png,image/webp,application/pdf" @change="onFile($event, 'license')" />
          <p v-if="form.license_object_key" class="muted tiny">已上传</p>
        </div>
        <div v-if="form.applicant_role === 'authorized'">
          <label>授权书</label>
          <input type="file" accept="image/jpeg,image/png,image/webp,application/pdf" @change="onFile($event, 'authorization')" />
          <p v-if="form.auth_object_key" class="muted tiny">已上传</p>
        </div>
        <div>
          <label>核验方式</label>
          <select v-model="form.verify_method">
            <option value="manual">人工审核</option>
            <option value="corporate_payment">对公打款</option>
            <option value="face">人脸核验</option>
          </select>
        </div>
        <div class="actions" style="margin-top:12px;">
          <button class="btn secondary" type="button" @click="enterpriseTrack.askClose()">取消</button>
          <button class="btn" type="submit" :disabled="saving || !canWrite">提交申请</button>
        </div>
      </form>
    </DraftFormModal>

    <p v-if="showPersonal && canWrite && !personalOpen" class="muted tiny">
      个人实名表单已收起。
      <button class="btn link" type="button" @click="personalOpen = true">继续填写</button>
    </p>
    <DraftFormModal
      v-if="showPersonal && canWrite"
      :track="personalTrack"
      :open="showPersonal && personalOpen"
      title="个人实名"
      subtitle="用于提额，不会把账号变成企业管理员。"
      label="个人实名"
      :dirty="personalDirty"
      :resumed="formResumed"
    >
      <form class="field-stack" @submit.prevent="submitPersonal">
        <div>
          <label>证件类型</label>
          <input v-model="personal.id_type" required placeholder="身份证" />
        </div>
        <div>
          <label>证件号码</label>
          <input v-model="personal.id_number" required autocomplete="off" />
        </div>
        <div class="actions" style="margin-top:12px;">
          <button class="btn secondary" type="button" @click="personalTrack.askClose()">取消</button>
          <button class="btn secondary" type="submit" :disabled="saving">提交个人实名</button>
        </div>
      </form>
    </DraftFormModal>

    <DraftDock :drafts="formDrafts" :hidden="formAnyOpen" @open="pageDraft.resume" @drop="pageDraft.drop" />
  </section>
</template>

<script setup>
import { computed, onMounted, reactive, ref, watch } from 'vue'
import { api } from '../api'
import { applyIdentity, hasCap, session } from '../auth'
import DraftDock from '../components/DraftDock.vue'
import DraftFormModal from '../components/DraftFormModal.vue'
import { useDraftPage } from '../composables/formDraft'

const record = ref({ status: 'none' })
const error = ref('')
const notice = ref('')
const saving = ref(false)
const paidAmount = ref('')
const payOpen = ref(true)
const enterpriseOpen = ref(true)
const personalOpen = ref(true)
const form = reactive({
  company_name: '',
  credit_code: '',
  legal_person: '',
  applicant_role: 'legal',
  license_object_key: '',
  auth_object_key: '',
  verify_method: 'manual',
})
const personal = reactive({ id_type: '', id_number: '' })

const pageDraft = useDraftPage('kyc')
const formDrafts = pageDraft.drafts
const formResumed = pageDraft.resumed
const formAnyOpen = pageDraft.anyOpen

function enterprisePayload() {
  return {
    company_name: form.company_name,
    credit_code: form.credit_code,
    legal_person: form.legal_person,
    applicant_role: form.applicant_role,
    license_object_key: form.license_object_key,
    auth_object_key: form.auth_object_key,
    verify_method: form.verify_method,
  }
}

const payTrack = pageDraft.track({
  kind: 'pay',
  open: payOpen,
  isOpen: () => !!(record.value.payment && record.value.status === 'reviewing' && payOpen.value),
  setOpen(on) {
    payOpen.value = !!on
  },
  slot: () => `pay:${record.value.id || 'new'}`,
  payload: () => ({ paidAmount: paidAmount.value }),
  title: () => '确认对公打款',
  hint: () => paidAmount.value,
  apply(payload) {
    paidAmount.value = payload.paidAmount || ''
  },
})
const payDirty = payTrack.dirty

const enterpriseTrack = pageDraft.track({
  kind: 'enterprise',
  open: enterpriseOpen,
  isOpen: () => showEnterpriseForm.value && enterpriseOpen.value,
  setOpen(on) {
    enterpriseOpen.value = !!on
  },
  slot: () => 'enterprise:new',
  payload: enterprisePayload,
  title: () => (isAdmin.value ? '补交企业证件' : '申请企业管理员'),
  hint: () => form.company_name,
  apply(payload) {
    Object.assign(form, {
      company_name: '',
      credit_code: '',
      legal_person: '',
      applicant_role: 'legal',
      license_object_key: '',
      auth_object_key: '',
      verify_method: 'manual',
    }, payload)
  },
})
const enterpriseDirty = enterpriseTrack.dirty

const personalTrack = pageDraft.track({
  kind: 'personal',
  open: personalOpen,
  isOpen: () => showPersonal.value && canWrite.value && personalOpen.value,
  setOpen(on) {
    personalOpen.value = !!on
  },
  slot: () => 'personal:new',
  payload: () => ({ id_type: personal.id_type, id_number: personal.id_number }),
  title: () => '个人实名',
  hint: () => personal.id_type,
  apply(payload) {
    personal.id_type = payload.id_type || ''
    personal.id_number = payload.id_number || ''
  },
})
const personalDirty = personalTrack.dirty

const canWrite = computed(() => hasCap('kyc.write'))
const isAdmin = computed(() => (session.roles || []).includes('tenant_admin'))
const waiting = computed(() => ['submitted', 'reviewing', 'rejected'].includes(record.value.status) && record.value.subject === 'enterprise')
const showEnterpriseForm = computed(() => {
  if (!canWrite.value) return false
  if (record.value.status === 'submitted' || record.value.status === 'reviewing') return false
  if (record.value.subject === 'enterprise' && record.value.status === 'verified') return false
  return true
})
const showPersonal = computed(() => {
  if (isAdmin.value || record.value.subject === 'enterprise') return false
  return record.value.status !== 'verified' && record.value.status !== 'submitted' && record.value.status !== 'reviewing'
})

watch(showEnterpriseForm, (on) => {
  if (on) enterpriseOpen.value = true
})
watch(showPersonal, (on) => {
  if (on) personalOpen.value = true
})
watch(() => record.value.payment && record.value.status === 'reviewing', (on) => {
  if (on) payOpen.value = true
})

function formatTime(v) {
  if (!v) return '—'
  return String(v).replace('T', ' ').replace('Z', '').slice(0, 19)
}
function roleText(v) {
  if (v === 'legal') return '法定代表人'
  if (v === 'authorized') return '被授权人'
  return '—'
}
function methodText(v) {
  if (v === 'manual') return '人工审核'
  if (v === 'corporate_payment') return '对公打款'
  if (v === 'face') return '人脸核验'
  return '—'
}
function statusText(v) {
  if (v === 'submitted') return '待审核'
  if (v === 'reviewing') return '审核中'
  if (v === 'verified') return '已通过'
  if (v === 'rejected') return '已驳回'
  return v || '—'
}
function explain(e) {
  if (e.code === 'KYC_OPEN') return '已有申请正在审核'
  if (e.code === 'KYC_VERIFIED') return '企业认证已通过'
  if (e.code === 'AMOUNT_MISMATCH') return '金额不一致，请按页面上的金额重新填写'
  if (e.code === 'PAYMENT_FAILED') return '对公金额多次不一致，申请已驳回'
  if (e.message === 'company_name is required') return '请填写企业名称'
  if (e.message === 'credit_code is required') return '请填写 18 位统一社会信用代码'
  if (e.message === 'legal_person is required') return '请填写法定代表人'
  if (e.message === 'document is required') return '请先上传营业执照或授权书'
  if (e.message === 'file must be jpg, png, webp or pdf') return '只接受 jpg、png、webp 或 pdf'
  if (e.message === 'file too large (max 8MB)') return '文件不能超过 8MB'
  if (e.message === 'object store not configured') return '材料存储未配置'
  if (e.message === 'face provider not configured') return '人脸核验通道尚未接入'
  return e.message
}

async function load() {
  record.value = await api.getKYC()
  if (record.value?.status === 'verified' && record.value?.subject === 'enterprise' && !isAdmin.value) {
    const me = await api.me()
    applyIdentity(me)
    notice.value = '审核已通过，当前账号已是企业管理员'
  }
}

async function onFile(event, kind) {
  const file = event.target.files && event.target.files[0]
  if (!file) return
  saving.value = true
  error.value = ''
  try {
    const data = await api.uploadKYCDocument(file, kind)
    if (kind === 'license') form.license_object_key = data.object_key
    else form.auth_object_key = data.object_key
  } catch (e) {
    error.value = explain(e)
  } finally {
    saving.value = false
  }
}

async function submitEnterprise() {
  saving.value = true
  error.value = ''
  notice.value = ''
  try {
    record.value = await api.submitKYC({
      subject: 'enterprise',
      company_name: form.company_name.trim(),
      credit_code: form.credit_code.trim(),
      legal_person: form.legal_person.trim(),
      applicant_role: form.applicant_role,
      license_object_key: form.license_object_key,
      auth_object_key: form.applicant_role === 'authorized' ? form.auth_object_key : '',
      verify_method: form.verify_method,
    })
    enterpriseTrack.settle()
    notice.value = form.verify_method === 'corporate_payment' ? '请按下面的账户和金额完成对公打款' : '已提交，等待审核'
  } catch (e) {
    error.value = explain(e)
  } finally {
    saving.value = false
  }
}

async function submitPersonal() {
  saving.value = true
  error.value = ''
  notice.value = ''
  try {
    record.value = await api.submitKYC({ ...personal })
    personal.id_number = ''
    personalTrack.settle()
    notice.value = '已提交，等待审核'
  } catch (e) {
    error.value = explain(e)
  } finally {
    saving.value = false
  }
}

async function confirmPay() {
  saving.value = true
  error.value = ''
  notice.value = ''
  try {
    record.value = await api.confirmKYCPayment(record.value.id, paidAmount.value.trim())
    payTrack.settle()
    if (record.value.status === 'verified') {
      const me = await api.me()
      applyIdentity(me)
      notice.value = '金额核对通过，当前账号已是企业管理员'
    }
  } catch (e) {
    error.value = explain(e)
    if (e.code === 'PAYMENT_FAILED') await load()
  } finally {
    saving.value = false
  }
}

async function startFace() {
  saving.value = true
  error.value = ''
  try {
    await api.startFaceKYC(record.value.id)
    await load()
    notice.value = '已发起人脸核验。通道尚未接入时，申请保持审核中。'
  } catch (e) {
    error.value = explain(e)
  } finally {
    saving.value = false
  }
}

onMounted(async () => {
  try {
    await load()
    if (showEnterpriseForm.value) enterpriseTrack.present(false)
    if (showPersonal.value && canWrite.value) personalTrack.present(false)
    if (record.value.payment && record.value.status === 'reviewing') payTrack.present(false)
  } catch (e) {
    error.value = explain(e)
  }
})
</script>