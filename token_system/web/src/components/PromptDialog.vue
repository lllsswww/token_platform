<template>
  <div v-if="textState.open" class="dlg-mask" @mousedown.self="settleText(false)" @keydown.esc="settleText(false)">
    <form class="dlg" role="dialog" aria-modal="true" aria-labelledby="prompt-title" @submit.prevent="submit">
      <h2 id="prompt-title" class="dlg-title">{{ textState.title }}</h2>
      <p v-if="textState.message" class="dlg-msg">{{ textState.message }}</p>
      <label v-if="textState.label" for="prompt-field">{{ textState.label }}</label>
      <textarea
        v-if="textState.multiline"
        id="prompt-field"
        ref="field"
        v-model="typed"
        rows="4"
        :maxlength="textState.maxLength"
        @keydown.enter.ctrl.prevent="submit"
        @keydown.enter.meta.prevent="submit"
      />
      <input
        v-else
        id="prompt-field"
        ref="field"
        v-model="typed"
        autocomplete="off"
        :maxlength="textState.maxLength"
        @keydown.enter.prevent="submit"
      />
      <p v-if="textState.minLength > 0" class="dlg-count" :class="{ bad: !ok }">至少 {{ textState.minLength }} 个字，当前 {{ count }} 个</p>
      <div class="dlg-actions">
        <button type="button" class="btn secondary" @click="settleText(false)">{{ textState.cancelText }}</button>
        <button type="submit" class="btn" :disabled="!ok">{{ textState.confirmText }}</button>
      </div>
    </form>
  </div>
</template>

<script setup>
import { computed, nextTick, ref, watch } from 'vue'
import { settleText, textState, textValid } from '../composables/useConfirm'

const typed = ref('')
const field = ref(null)

const count = computed(() => Array.from(typed.value.trim()).length)
const ok = computed(() => textValid(textState, typed.value))

watch(
  () => textState.open,
  async (open) => {
    if (!open) return
    typed.value = textState.value
    await nextTick()
    field.value?.focus()
    field.value?.select?.()
  },
)

function submit() {
  if (ok.value) settleText(true, typed.value)
}
</script>
