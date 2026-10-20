<template>
  <section class="card">
    <p v-if="record.status !== 'verified'" class="fee-banner">请先完成实名认证。未通过时不能后付、上调信用额度、对公打款或开放企业邮箱域。</p>
    <div v-if="error" class="alert err">{{ error }}</div>
    <div v-if="notice" class="alert ok">{{ notice }}</div>
    <p v-if="record.reject_reason" class="alert err">驳回原因：{{ record.reject_reason }}</p>

    <article v-if="record.status === 'verified'" class="kyc-card">
      <div class="drawer-head">
        <h2>已完成实名认证</h2>
        <span v-if="personal" class="muted tiny">变更为企业账户需更换认证主体，本页不能改写已通过的记录。</span>
      </div>
      <div class="kyc-grid">
        <div><span>认证状态</span>已认证</div>
        <div><span>认证类型</span>{{ personal ? '个人' : '企业' }}</div>
        <div><span>证件类型</span>{{ record.id_type || '—' }}</div>
        <div><span>证件号码</span>{{ record.id_number_mask || '—' }}</div>
        <div><span>认证时间</span>{{ formatTime(record.verified_at || record.created_at) }}</div>
      </div>
    </article>

    <form v-if="canWrite && record.status !== 'verified'" class="field-stack" @submit.prevent="submit">
      <div>
        <label>证件类型</label>
        <input v-model="form.id_type" required :placeholder="personal ? '身份证' : '营业执照'" />
      </div>
      <div>
        <label>证件号码</label>
        <input v-model="form.id_number" required autocomplete="off" />
      </div>
      <div>
        <label>材料对象键（可选）</label>
        <input v-model="form.doc_object_key" placeholder="kyc/…" />
      </div>
      <button class="btn" type="submit" :disabled="saving">提交</button>
    </form>
  </section>
</template>

<script setup>
import { computed, onMounted, reactive, ref } from 'vue'
import { api } from '../api'
import { hasCap, session } from '../auth'

const record = ref({ status: 'none' })
const error = ref('')
const notice = ref('')
const saving = ref(false)
const form = reactive({ id_type: '', id_number: '', doc_object_key: '' })
const personal = computed(() => session.data_scope?.tenant_kind === 'personal')
const canWrite = computed(() => hasCap('kyc.write'))
function formatTime(v) {
  if (!v) return '—'
  return String(v).replace('T', ' ').replace('Z', '').slice(0, 19)
}

async function load() {
  record.value = await api.getKYC()
}

async function submit() {
  saving.value = true
  error.value = ''
  notice.value = ''
  try {
    record.value = await api.submitKYC({ ...form })
    form.id_number = ''
    notice.value = '已提交，等待审核'
  } catch (e) {
    error.value = e.message
  } finally {
    saving.value = false
  }
}

onMounted(async () => {
  try {
    await load()
  } catch (e) {
    error.value = e.message
  }
})
</script>
