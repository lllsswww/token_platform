<template>
  <div class="toast-stack" aria-live="polite">
    <div v-for="t in toasts" :key="t.id" class="toast" :class="'toast-' + t.kind" :role="t.kind === 'error' ? 'alert' : 'status'">
      <div class="toast-body">
        <div class="toast-msg">{{ t.message }}</div>
        <div v-if="t.hint" class="toast-hint">{{ t.hint }}</div>
        <button v-if="t.requestId" type="button" class="btn link btn-sm toast-copy" @click="copy(t)">
          {{ copied === t.id ? '已复制' : '复制请求编号 ' + t.requestId }}
        </button>
      </div>
      <button type="button" class="toast-close" aria-label="关闭" @click="dismissToast(t.id)">×</button>
    </div>
  </div>
</template>

<script setup>
import { ref } from 'vue'
import { toasts, dismissToast, copyText } from '../composables/useToast'

const copied = ref(0)

async function copy(t) {
  if (await copyText(t.requestId)) {
    copied.value = t.id
    setTimeout(() => {
      if (copied.value === t.id) copied.value = 0
    }, 1500)
  }
}
</script>
