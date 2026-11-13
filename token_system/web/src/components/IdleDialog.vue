<template>
  <div v-if="idleState.warning" class="dlg-mask">
    <div ref="box" class="dlg dlg-caution" role="alertdialog" aria-modal="true" aria-labelledby="idle-title" aria-describedby="idle-msg" tabindex="-1">
      <h2 id="idle-title" class="dlg-title">长时间没有操作</h2>
      <p id="idle-msg" class="dlg-msg">
        为保护账号安全，将在 <strong data-idle-remaining>{{ idleState.remainingSec }}</strong> 秒后自动退出登录。
      </p>
      <div class="dlg-actions">
        <button ref="keep" type="button" class="btn" data-idle-keep @click="keepIdleSessionAlive">继续使用</button>
      </div>
    </div>
  </div>
</template>

<script setup>
import { nextTick, ref, watch } from 'vue'
import { idleState, keepIdleSessionAlive } from '../composables/useIdleSession'

const keep = ref(null)

watch(
  () => idleState.warning,
  async (open) => {
    if (!open) return
    await nextTick()
    keep.value?.focus()
  },
)
</script>
