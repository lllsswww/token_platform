<template>
  <section class="card">
    <div v-if="error" class="alert err">{{ error }}</div>
    <div v-if="notice" class="alert ok">{{ notice }}</div>
    <p v-if="currentEmail">当前邮箱：<span class="mono">{{ currentEmail }}</span> <span class="tiny muted">{{ statusText }}</span></p>
    <p v-else>当前邮箱：未绑定</p>
    <p v-if="!emailOpen" class="muted tiny">
      <button class="btn link" type="button" @click="reopenEmail">绑定或更换企业邮箱</button>
    </p>
    <DraftFormModal
      :track="emailTrack"
      :open="emailOpen"
      title="绑定企业邮箱"
      subtitle="验证码发出前，已验证地址保持不变。"
      label="邮箱"
      :dirty="emailDirty"
      :resumed="formResumed"
    >
      <form class="field-stack" @submit.prevent="submit">
        <div>
          <label for="enterprise-email">企业邮箱</label>
          <input id="enterprise-email" v-model="email" type="email" required placeholder="name@company.com" />
        </div>
        <div class="actions" style="margin-top:12px;">
          <button class="btn secondary" type="button" @click="emailTrack.askClose()">取消</button>
          <button class="btn" type="submit" :disabled="saving">{{ saving ? '提交中…' : '发送验证码' }}</button>
        </div>
      </form>
    </DraftFormModal>
    <DraftFormModal
      :track="codeTrack"
      :open="awaitingCode && codeOpen"
      title="验证企业邮箱"
      subtitle="新邮箱验证通过前，已验证地址保持不变。"
      label="验证码"
      :dirty="codeDirty"
      :resumed="formResumed"
    >
      <form class="field-stack" @submit.prevent="verify">
        <div>
          <label for="email-code">验证码</label>
          <input id="email-code" v-model="code" required autocomplete="one-time-code" placeholder="粘贴验证码" />
        </div>
        <p v-if="devCode" class="muted tiny">开发环境验证码 {{ devCode }}</p>
        <p v-if="pending" class="muted tiny">新邮箱验证通过前，已验证地址保持不变。上一封验证码不能再使用。</p>
        <div class="actions" style="margin-top:12px;">
          <button class="btn secondary" type="button" @click="codeTrack.askClose()">取消</button>
          <button class="btn" type="submit" :disabled="saving">验证</button>
        </div>
      </form>
    </DraftFormModal>
    <p v-if="awaitingCode && !codeOpen" class="muted tiny">
      等待邮箱验证码。
      <button class="btn link" type="button" @click="codeOpen = true">继续填写</button>
    </p>

    <DraftDock :drafts="formDrafts" :hidden="formAnyOpen" @open="pageDraft.resume" @drop="pageDraft.drop" />
  </section>
</template>

<script setup>
import { computed, nextTick, onMounted, ref, watch } from 'vue'
import { api } from '../api'
import { applyIdentity, session } from '../auth'
import DraftDock from '../components/DraftDock.vue'
import DraftFormModal from '../components/DraftFormModal.vue'
import { useDraftPage } from '../composables/formDraft'

const email = ref(session.user?.email || '')
const code = ref('')
const devCode = ref('')
const awaitingCode = ref(false)
const pending = ref(false)
const error = ref('')
const notice = ref('')
const saving = ref(false)
const emailOpen = ref(true)
const codeOpen = ref(false)

const pageDraft = useDraftPage('enterprise-email')
const formDrafts = pageDraft.drafts
const formResumed = pageDraft.resumed
const formAnyOpen = pageDraft.anyOpen

const emailTrack = pageDraft.track({
  kind: 'email',
  open: emailOpen,
  slot: () => 'email:bind',
  payload: () => ({ email: email.value }),
  title: () => '绑定企业邮箱',
  hint: () => email.value,
  apply(payload) {
    email.value = payload.email || ''
  },
})
const emailDirty = emailTrack.dirty

const codeTrack = pageDraft.track({
  kind: 'code',
  open: codeOpen,
  isOpen: () => awaitingCode.value && codeOpen.value,
  setOpen(on) {
    codeOpen.value = !!on
  },
  slot: () => 'email:code',
  payload: () => ({ code: code.value }),
  title: () => '验证企业邮箱',
  hint: () => email.value,
  apply(payload) {
    code.value = payload.code || ''
  },
})
const codeDirty = codeTrack.dirty

watch(awaitingCode, (on) => {
  if (on) nextTick(() => codeTrack.present(false))
})

function reopenEmail() {
  emailTrack.present(false)
}

onMounted(() => {
  emailTrack.present(false)
})

const currentEmail = computed(() => session.user?.email || '')
const statusText = computed(() => {
  const status = session.user?.email_status
  if (status === 'verified') return '已验证'
  if (status === 'unverified') return '未验证，充值会被拦住'
  if (status === 'unbound') return '未绑定'
  return status || ''
})

function explain(e) {
  if (e.code === 'ENTERPRISE_EMAIL_DENIED') return '个人账号不能绑定企业邮箱'
  if (e.code === 'ENTERPRISE_DOMAIN') return '请主账号先在账号页登记并验证本企业的邮箱域'
  if (e.code === 'EMAIL_TAKEN') return '这个邮箱已被其他账号使用'
  if (e.message === 'invalid email') return '请填写有效邮箱'
  if (e.message === 'invalid token') return '验证码不正确或已失效'
  return e.message
}

async function refreshMe() {
  applyIdentity(await api.me())
}

async function submit() {
  saving.value = true
  error.value = ''
  notice.value = ''
  devCode.value = ''
  try {
    const data = await api.bindEnterpriseEmail(email.value.trim())
    pending.value = data.pending === true
    awaitingCode.value = true
    if (data.verify_token) devCode.value = data.verify_token
    notice.value = pending.value
      ? '验证码已发出。通过之前，当前已验证邮箱保持可用。'
      : '验证码已发出。通过之前不能充值。'
    emailTrack.settle()
    emailOpen.value = false
    await refreshMe()
  } catch (e) {
    error.value = explain(e)
  } finally {
    saving.value = false
  }
}

async function verify() {
  saving.value = true
  error.value = ''
  notice.value = ''
  try {
    await api.verifyEmail(code.value.trim())
    code.value = ''
    codeTrack.settle()
    awaitingCode.value = false
    codeOpen.value = false
    pending.value = false
    devCode.value = ''
    await refreshMe()
    email.value = session.user?.email || email.value
    notice.value = '企业邮箱已验证'
  } catch (e) {
    error.value = explain(e)
  } finally {
    saving.value = false
  }
}
</script>