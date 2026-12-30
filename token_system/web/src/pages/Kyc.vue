<template>
  <section class="card">
    <div v-if="error" class="alert err">{{ error }}</div>
    <div v-if="notice" class="alert ok">{{ notice }}</div>

    <div class="kyc-entries">
    <article class="kyc-card" data-kyc-entry="personal">
      <div class="drawer-head">
        <h2>个人实名认证</h2>
        <span class="badge" :class="statusBadge(personalStatus)">{{ statusText(personalStatus) }}</span>
      </div>
      <div v-if="personalStatus === 'verified'" class="kyc-grid">
        <div><span>证件类型</span>{{ personalRec.id_type || '—' }}</div>
        <div><span>证件号码</span>{{ personalRec.id_number_mask || '—' }}</div>
        <div><span>认证时间</span>{{ formatTime(personalRec.verified_at || personalRec.created_at) }}</div>
      </div>
      <p v-else-if="personalStatus === 'submitted' || personalStatus === 'reviewing'" class="muted tiny">已提交，等待审核。</p>
      <template v-else>
        <p v-if="personalRec.reject_reason" class="alert err">驳回原因：{{ personalRec.reject_reason }}</p>
        <p class="muted tiny">用于提额，不会把账号变成企业管理员。</p>
        <div v-if="showPersonal" class="actions">
          <button class="btn" type="button" @click="openPersonal">{{ personalStatus === 'rejected' ? '重新提交' : '去认证' }}</button>
        </div>
      </template>
    </article>

    <article class="kyc-card" data-kyc-entry="enterprise">
      <div class="drawer-head">
        <h2>企业认证</h2>
        <span class="badge" :class="statusBadge(enterpriseStatus)">{{ statusText(enterpriseStatus) }}</span>
      </div>
      <template v-if="enterpriseStatus === 'verified'">
        <div class="kyc-grid">
          <div><span>企业名称</span>{{ enterpriseRec.company_name || '—' }}</div>
          <div><span>证件号码</span>{{ enterpriseRec.id_number_mask || '—' }}</div>
          <div><span>认证时间</span>{{ formatTime(enterpriseRec.verified_at || enterpriseRec.created_at) }}</div>
        </div>
        <p class="muted tiny">{{ isAdmin ? '当前账号已是企业管理员，可以创建子账号、邀请成员，并分配权限和额度。' : '审核已通过。刷新身份后即可管理子账号和额度。' }}</p>
      </template>
      <template v-else-if="enterpriseWaiting">
        <div class="kyc-grid">
          <div><span>企业名称</span>{{ enterpriseRec.company_name || '—' }}</div>
          <div><span>统一社会信用代码</span>{{ enterpriseRec.id_number_mask || '—' }}</div>
          <div><span>法定代表人</span>{{ enterpriseRec.legal_person || '—' }}</div>
          <div><span>申请人</span>{{ roleText(enterpriseRec.applicant_role) }}</div>
          <div><span>核验方式</span>{{ methodText(enterpriseRec.verify_method) }}</div>
          <div><span>状态</span>{{ statusText(enterpriseRec.status) }}</div>
        </div>
        <p v-if="enterpriseRec.reject_reason" class="alert err">驳回原因：{{ enterpriseRec.reject_reason }}</p>
        <p v-else-if="enterpriseRec.verify_method === 'manual'" class="muted tiny">材料已提交，等待平台人工审核。通过后刷新身份，即可管理子账号和额度。</p>
        <p v-if="enterpriseRec.payment && enterpriseRec.status === 'reviewing' && !enterpriseRec.payment.dispatched && !enterpriseRec.payment.expected_amount" class="muted tiny">
          等待平台向对公账户 {{ enterpriseRec.payment.account_name }}（{{ enterpriseRec.payment.bank }} {{ enterpriseRec.payment.account_no }}）打入 0.01 到 9.99 元。页面不显示金额，到账后再回填。
        </p>
        <div v-if="canConfirmPay" class="actions">
          <button class="btn" type="button" @click="payTrack.openFresh()">回填金额</button>
        </div>
        <div v-if="enterpriseRec.verify_method === 'face'" class="field-stack">
          <div>
            <label>法定代表人身份证号</label>
            <input v-model="legalID" maxlength="18" autocomplete="off" placeholder="与申请时填写的一致" />
          </div>
          <div class="actions">
            <button class="btn secondary" type="button" :disabled="saving" @click="startFace">发起人脸核验</button>
            <button v-if="faceURL" class="btn" type="button" :disabled="saving" @click="queryFace">我已完成人脸核验</button>
          </div>
          <p v-if="faceURL" class="muted tiny">已打开支付宝核验页。法人用支付宝扫码完成人脸后，点「我已完成人脸核验」。</p>
          <p v-else class="muted tiny">未配置支付宝时，申请保持审核中，平台仍可人工处理。</p>
        </div>
      </template>
      <template v-else>
        <p v-if="enterpriseRec.reject_reason" class="alert err">驳回原因：{{ enterpriseRec.reject_reason }}</p>
        <p class="muted tiny">{{ isAdmin ? '主账号已开通。补交证件并通过后，才能后付、提额、对公和开放邮箱域。' : '提交营业执照。不是法定代表人时，还要上传授权书。审核通过后，这个账号成为企业管理员。' }}</p>
        <div v-if="showEnterpriseForm" class="actions">
          <button class="btn" type="button" @click="enterpriseTrack.openFresh()">{{ enterpriseStatus === 'rejected' ? '重新提交' : (isAdmin ? '补交企业证件' : '申请企业管理员') }}</button>
        </div>
      </template>
    </article>
    </div>

    <DraftFormModal
      v-if="canConfirmPay"
      :track="payTrack"
      :open="canConfirmPay && payOpen"
      title="回填到账金额"
      :subtitle="enterpriseRec.payment && enterpriseRec.payment.expected_amount ? '向页面上的账户打入相同金额，再在此处回填。' : '按银行流水填写平台打入的金额。页面不会显示这笔金额。'"
      label="打款"
      :dirty="payDirty"
      :resumed="formResumed"
    >
      <form class="field-stack" @submit.prevent="confirmPay">
        <p v-if="enterpriseRec.payment && enterpriseRec.payment.expected_amount">请向以下账户打入页面上的金额，再回填同一金额。</p>
        <p v-else>请打开对公账户的银行流水，填写刚到账的那一笔金额。连续填错 3 次，申请会被驳回。</p>
        <div class="kyc-grid">
          <div><span>{{ enterpriseRec.payment && enterpriseRec.payment.expected_amount ? '收款户名' : '收款账户' }}</span>{{ enterpriseRec.payment.account_name }}</div>
          <div><span>开户行</span>{{ enterpriseRec.payment.bank }}</div>
          <div><span>账号</span>{{ enterpriseRec.payment.account_no }}</div>
          <div v-if="enterpriseRec.payment && enterpriseRec.payment.expected_amount"><span>金额</span>{{ enterpriseRec.payment.expected_amount }}</div>
        </div>
        <div>
          <label>回填金额</label>
          <input v-model="paidAmount" required inputmode="decimal" placeholder="例如 1.37" />
        </div>
        <div class="actions" style="margin-top:12px;">
          <button class="btn secondary" type="button" @click="payTrack.askClose()">取消</button>
          <button class="btn" type="submit" :disabled="saving">确认金额</button>
        </div>
      </form>
    </DraftFormModal>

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
        <template v-if="form.verify_method === 'corporate_payment'">
          <div>
            <label>对公户名</label>
            <input v-model="form.bank_account_name" required maxlength="128" />
          </div>
          <div>
            <label>开户行</label>
            <input v-model="form.bank_name" required maxlength="128" />
          </div>
          <div>
            <label>对公账号</label>
            <input v-model="form.bank_account_no" required maxlength="32" inputmode="numeric" autocomplete="off" />
          </div>
          <p class="muted tiny">平台会向这个账户打入 0.01 到 9.99 元。页面不显示金额，到账后按银行流水回填。连续错 3 次，申请会被驳回。</p>
        </template>
        <div v-if="form.verify_method === 'face'">
          <label>法定代表人身份证号</label>
          <input v-model="form.legal_id_number" required maxlength="18" autocomplete="off" />
          <p class="muted tiny">用于法人支付宝扫码人脸核验。平台只保存校验值，不保存完整号码。发起核验时需要再填一次。</p>
        </div>
        <div class="actions" style="margin-top:12px;">
          <button class="btn secondary" type="button" @click="enterpriseTrack.askClose()">取消</button>
          <button class="btn" type="submit" :disabled="saving || !canWrite">提交申请</button>
        </div>
      </form>
    </DraftFormModal>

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
          <label for="personal-id-type">证件类型</label>
          <select id="personal-id-type" v-model="personal.id_type" required>
            <option value="" disabled>请选择</option>
            <option v-for="item in personalIdTypes" :key="item" :value="item">{{ item }}</option>
          </select>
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
import { computed, onMounted, reactive, ref } from 'vue'
import { api } from '../api'
import { applyIdentity, hasCap, session } from '../auth'
import DraftDock from '../components/DraftDock.vue'
import DraftFormModal from '../components/DraftFormModal.vue'
import { useDraftPage } from '../composables/formDraft'
import { usePolling } from '../composables/usePolling'

const record = ref({ status: 'none', personal_status: 'none', enterprise_status: 'none' })
const personalRec = ref({ status: 'none' })
const enterpriseRec = ref({ status: 'none' })
const error = ref('')
const notice = ref('')
const saving = ref(false)
const paidAmount = ref('')
const payOpen = ref(false)
const legalID = ref('')
const faceURL = ref('')
const enterpriseOpen = ref(false)
const personalOpen = ref(false)
const form = reactive({
  company_name: '',
  credit_code: '',
  legal_person: '',
  applicant_role: 'legal',
  license_object_key: '',
  auth_object_key: '',
  verify_method: 'manual',
  bank_account_name: '',
  bank_name: '',
  bank_account_no: '',
  legal_id_number: '',
})
const personalIdTypes = ['身份证', '护照', '港澳居民来往内地通行证', '台湾居民来往大陆通行证', '外国人永久居留身份证']
const personal = reactive({ id_type: '', id_number: '' })

function resetPersonal() {
  personal.id_type = ''
  personal.id_number = ''
}

function openPersonal() {
  personalTrack.openFresh(resetPersonal)
}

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
    bank_account_name: form.bank_account_name,
    bank_name: form.bank_name,
    bank_account_no: form.bank_account_no,
    legal_id_number: form.legal_id_number,
  }
}

const payTrack = pageDraft.track({
  kind: 'pay',
  open: payOpen,
  isOpen: () => canConfirmPay.value && payOpen.value,
  setOpen(on) {
    payOpen.value = !!on
  },
  slot: () => `pay:${enterpriseRec.value.id || 'new'}`,
  payload: () => ({ paidAmount: paidAmount.value }),
  title: () => '回填到账金额',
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
      bank_account_name: '',
      bank_name: '',
      bank_account_no: '',
      legal_id_number: '',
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
  afterClose() {
    resetPersonal()
  },
})
const personalDirty = personalTrack.dirty

const canWrite = computed(() => hasCap('kyc.write'))
const isAdmin = computed(() => (session.roles || []).includes('tenant_admin'))
const personalStatus = computed(() => record.value.personal_status || personalRec.value.status || 'none')
const enterpriseStatus = computed(() => record.value.enterprise_status || enterpriseRec.value.status || 'none')
const enterpriseWaiting = computed(() => enterpriseStatus.value === 'submitted' || enterpriseStatus.value === 'reviewing')
const showEnterpriseForm = computed(() => {
  if (!canWrite.value) return false
  const st = enterpriseStatus.value
  return st !== 'submitted' && st !== 'reviewing' && st !== 'verified'
})
const canConfirmPay = computed(() => {
  const pay = enterpriseRec.value.payment
  if (!pay || enterpriseStatus.value !== 'reviewing') return false
  return !!(pay.dispatched || pay.expected_amount)
})
const showPersonal = computed(() => {
  if (!canWrite.value) return false
  const st = personalStatus.value
  return st !== 'verified' && st !== 'submitted' && st !== 'reviewing'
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
  if (!v || v === 'none') return '未认证'
  if (v === 'submitted') return '待审核'
  if (v === 'reviewing') return '审核中'
  if (v === 'verified') return '已通过'
  if (v === 'rejected') return '已驳回'
  return v
}
function statusBadge(v) {
  if (v === 'verified') return 'on'
  if (v === 'rejected') return 'danger-badge'
  if (v === 'submitted' || v === 'reviewing') return 'warn'
  return 'off'
}
function explain(e) {
  if (e.code === 'KYC_OPEN') return '已有申请正在审核'
  if (e.code === 'KYC_VERIFIED') return '企业认证已通过'
  if (e.code === 'AMOUNT_MISMATCH') return '金额不一致，请按页面上的金额重新填写'
  if (e.code === 'PAYMENT_FAILED') return '对公金额多次不一致，申请已驳回'
  if (e.code === 'PAYMENT_NOT_DISPATCHED') return '平台还没有向对公账户打款，到账后再回填'
  if (e.code === 'FACE_NOT_PASSED') return '人脸核验还没通过，请在支付宝里完成后再试'
  if (e.code === 'FACE_NOT_STARTED') return '请先发起人脸核验'
  if (e.code === 'FACE_IDENTITY_MISSING') return '这次申请没有身份证号，请等驳回后重新提交'
  if (e.code === 'LEGAL_ID_MISMATCH') return '身份证号与申请时填写的不一致'
  if (e.code === 'INVOICE_KIND') return '请选择专票或普票'
  if (e.code === 'INVOICE_SPECIAL_PROFILE') return '专票需要填写地址、电话、开户行和账号'
  if (e.message === 'company_name is required') return '请填写企业名称'
  if (e.message === 'credit_code is required') return '请填写 18 位统一社会信用代码'
  if (e.message === 'legal_person is required') return '请填写法定代表人'
  if (e.message === 'bank account is required') return '请填写对公户名、开户行和 8 到 32 位账号'
  if (e.message === 'legal_id_number is required') return '请填写法定代表人的 18 位身份证号'
  if (e.message === 'document is required') return '请先上传营业执照或授权书'
  if (e.message === 'file must be jpg, png, webp or pdf') return '只接受 jpg、png、webp 或 pdf'
  if (e.message === 'file too large (max 8MB)') return '文件不能超过 8MB'
  if (e.message === 'object store not configured') return '材料存储未配置'
  if (e.message === 'face provider not configured') return '人脸核验通道尚未接入'
  return e.message
}

async function load() {
  const view = await api.getKYC()
  record.value = view || { status: 'none', personal_status: 'none', enterprise_status: 'none' }
  personalRec.value = view?.personal || { status: view?.personal_status || 'none' }
  enterpriseRec.value = view?.enterprise || { status: view?.enterprise_status || 'none' }
  if (enterpriseRec.value.status === 'verified' && !isAdmin.value) {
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
    await api.submitKYC({
      subject: 'enterprise',
      company_name: form.company_name.trim(),
      credit_code: form.credit_code.trim(),
      legal_person: form.legal_person.trim(),
      applicant_role: form.applicant_role,
      license_object_key: form.license_object_key,
      auth_object_key: form.applicant_role === 'authorized' ? form.auth_object_key : '',
      verify_method: form.verify_method,
      bank_account_name: form.verify_method === 'corporate_payment' ? form.bank_account_name.trim() : '',
      bank_name: form.verify_method === 'corporate_payment' ? form.bank_name.trim() : '',
      bank_account_no: form.verify_method === 'corporate_payment' ? form.bank_account_no.trim() : '',
      legal_id_number: form.verify_method === 'face' ? form.legal_id_number.trim() : '',
    })
    legalID.value = ''
    faceURL.value = ''
    enterpriseTrack.settle()
    const method = form.verify_method
    await load()
    notice.value = method === 'corporate_payment' ? '已提交。平台打款到账后，再按银行流水回填金额' : '已提交，等待审核'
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
    await api.submitKYC({ ...personal })
    personalTrack.settle()
    resetPersonal()
    await load()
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
    await api.confirmKYCPayment(enterpriseRec.value.id, paidAmount.value.trim())
    payTrack.settle()
    await load()
    if (enterpriseRec.value.status === 'verified') {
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
  notice.value = ''
  try {
    const data = await api.startFaceKYC(enterpriseRec.value.id, { legal_id_number: legalID.value.trim() })
    faceURL.value = data.verify_url || ''
    if (faceURL.value) window.open(faceURL.value, '_blank', 'noopener')
    await load()
    notice.value = faceURL.value ? '已打开发起页，请法人用支付宝完成人脸核验' : '已发起人脸核验。通道尚未接入时，申请保持审核中。'
  } catch (e) {
    error.value = explain(e)
  } finally {
    saving.value = false
  }
}

async function queryFace() {
  saving.value = true
  error.value = ''
  notice.value = ''
  try {
    const data = await api.queryFaceKYC(enterpriseRec.value.id)
    await load()
    if (data.passed) {
      const me = await api.me()
      applyIdentity(me)
      notice.value = '人脸核验通过，当前账号已是企业管理员'
    }
  } catch (e) {
    error.value = explain(e)
  } finally {
    saving.value = false
  }
}

onMounted(async () => {
  try {
    await load()
  } catch (e) {
    error.value = explain(e)
  }
})

usePolling(async () => {
  try {
    await load()
  } catch (e) {
    error.value = explain(e)
    throw e
  }
}, { interval: 60000 })
</script>