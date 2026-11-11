<template>
  <div v-if="confirmState.open" class="dlg-mask" @mousedown.self="settleConfirm(false)" @keydown.esc="settleConfirm(false)">
    <div ref="box" class="dlg" :class="'dlg-' + confirmState.level" role="alertdialog" aria-modal="true" aria-labelledby="dlg-title" tabindex="-1">
      <h2 id="dlg-title" class="dlg-title">{{ confirmState.title }}</h2>
      <p v-if="confirmState.message" class="dlg-msg">{{ confirmState.message }}</p>
      <ul v-if="confirmState.impact.length" class="dlg-impact">
        <li v-for="line in confirmState.impact" :key="line">{{ line }}</li>
      </ul>
      <div v-if="confirmState.level === 'danger'" class="dlg-expect">
        <label for="dlg-typed">请输入 <strong>{{ confirmState.expect }}</strong> 以确认</label>
        <input id="dlg-typed" v-model="typed" autocomplete="off" @keydown.enter.prevent="submit" />
      </div>
      <div class="dlg-actions">
        <button type="button" class="btn secondary" @click="settleConfirm(false)">{{ confirmState.cancelText }}</button>
        <button
          type="button"
          class="btn"
          :class="{ danger: confirmState.level === 'danger' }"
          :disabled="!canConfirm"
          @click="submit"
        >
          {{ confirmState.confirmText }}
        </button>
      </div>
    </div>
  </div>
</template>

<script setup>
import { computed, nextTick, ref, watch } from 'vue'
import { confirmState, settleConfirm, typedMatches } from '../composables/useConfirm'

const typed = ref('')
const box = ref(null)

const canConfirm = computed(() => confirmState.level !== 'danger' || typedMatches(confirmState.expect, typed.value))

watch(
  () => confirmState.open,
  async (open) => {
    if (!open) return
    typed.value = ''
    await nextTick()
    const input = box.value?.querySelector('input')
    ;(input || box.value)?.focus()
  },
)

function submit() {
  if (canConfirm.value) settleConfirm(true)
}
</script>
