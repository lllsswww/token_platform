<template>
  <div v-if="reauthState.open" class="dlg-mask" @keydown.esc="cancelReauth">
    <form class="dlg" role="dialog" aria-modal="true" aria-labelledby="reauth-title" @submit.prevent="submit">
      <h2 id="reauth-title" class="dlg-title">{{ reauthState.mode === 'password' ? '请再次验证身份' : '填写操作原因' }}</h2>
      <template v-if="reauthState.mode === 'password'">
        <p class="dlg-msg">这是高风险操作，请输入当前登录账号的密码，验证通过后会自动继续。</p>
        <label for="reauth-pw">登录密码</label>
        <input id="reauth-pw" ref="field" v-model="value" type="password" autocomplete="current-password" :disabled="reauthState.busy" />
      </template>
      <template v-else>
        <p class="dlg-msg">{{ reauthState.hint || '这类操作会写入审计，请填写操作原因。' }}</p>
        <label for="reauth-reason">操作原因</label>
        <input id="reauth-reason" ref="field" v-model="value" autocomplete="off" maxlength="200" />
      </template>
      <div v-if="reauthState.error" class="alert err" role="alert">{{ reauthState.error }}</div>
      <div class="dlg-actions">
        <button type="button" class="btn secondary" :disabled="reauthState.busy" @click="cancelReauth">取消</button>
        <button type="submit" class="btn" :disabled="reauthState.busy">{{ reauthState.busy ? '验证中…' : '确定' }}</button>
      </div>
    </form>
  </div>
</template>

<script setup>
import { nextTick, ref, watch } from 'vue'
import { reauthState, submitReauth, submitReason, cancelReauth } from '../composables/useReauth'

const value = ref('')
const field = ref(null)

watch(
  () => reauthState.open,
  async (open) => {
    if (!open) {
      value.value = '' // never keep a password around
      return
    }
    value.value = ''
    await nextTick()
    field.value?.focus()
  },
)

function submit() {
  if (reauthState.mode === 'password') submitReauth(value.value)
  else submitReason(value.value)
}
</script>
