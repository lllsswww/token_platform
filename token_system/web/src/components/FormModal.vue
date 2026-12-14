<template>
  <Teleport to="body" :disabled="!liveTeleport">
    <div
      v-if="open"
      class="form-modal-mask"
      data-form-mask
      v-bind="$attrs"
      @mousedown.self="requestClose"
      @click.self="requestClose"
      @keydown.esc.stop.prevent="onEscape"
    >
      <div
        ref="panel"
        class="form-modal"
        :class="{ 'is-wide': wide }"
        data-form-modal
        role="dialog"
        aria-modal="true"
        :aria-label="label || title"
        tabindex="-1"
      >
        <header class="form-modal-head">
          <div class="form-modal-titles">
            <h2>{{ title }}</h2>
            <p v-if="subtitle" class="muted tiny">{{ subtitle }}</p>
          </div>
          <button class="form-modal-x" type="button" data-modal-close aria-label="关闭" @click="requestClose">关闭</button>
        </header>
        <div class="form-modal-body">
          <p v-if="resumed" class="form-modal-note" data-draft-note>
            已恢复上次留下的草稿。{{ secretNote ? '密码和密钥需要重新填写。' : '' }}
          </p>
          <slot />
        </div>
        <footer v-if="$slots.footer" class="form-modal-foot">
          <slot name="footer" :request-close="requestClose" />
        </footer>
      </div>

      <div v-if="guardOpen" class="form-guard-mask" data-form-guard @mousedown.stop>
        <div class="form-guard" role="alertdialog" aria-modal="true" aria-labelledby="form-guard-title">
          <h3 id="form-guard-title">还有未提交的更改</h3>
          <p>这些内容还没保存。可以存成草稿，之后从页面右下角继续；放弃会丢掉这次修改。</p>
          <p v-if="secretNote" class="muted tiny">密码和密钥不会写入草稿。</p>
          <div class="form-guard-actions">
            <button ref="draftBtn" class="btn" type="button" data-guard-draft @click="keep">保存草稿</button>
            <button class="btn danger" type="button" data-guard-discard @click="discard">放弃</button>
            <button ref="stayBtn" class="btn secondary" type="button" data-guard-cancel @click="cancelClose">取消关闭</button>
          </div>
        </div>
      </div>
    </div>
  </Teleport>
</template>

<script setup>
import { nextTick, onUnmounted, ref, watch } from 'vue'
import { lockBody } from '../composables/formDraft'

defineOptions({ inheritAttrs: false })

const liveTeleport = !import.meta.env.VITEST

const props = defineProps({
  open: { type: Boolean, default: false },
  title: { type: String, default: '' },
  subtitle: { type: String, default: '' },
  label: { type: String, default: '' },
  dirty: { type: Boolean, default: false },
  guard: { type: Boolean, default: true },
  wide: { type: Boolean, default: false },
  resumed: { type: Boolean, default: false },
  secretNote: { type: Boolean, default: false },
})

const emit = defineEmits(['close', 'draft', 'stay'])

const panel = ref(null)
const stayBtn = ref(null)
const guardOpen = ref(false)
let held = false

function setLock(on) {
  if (on === held) return
  held = on
  lockBody(on)
}

function focusPanel() {
  const input = panel.value?.querySelector('input:not([type="hidden"]):not([readonly]), select, textarea')
  ;(input || panel.value)?.focus()
}

watch(
  () => props.open,
  async (open) => {
    guardOpen.value = false
    setLock(!!open)
    if (!open) return
    await nextTick()
    focusPanel()
  },
  { immediate: true },
)

watch(guardOpen, async (open) => {
  if (!open) return
  await nextTick()
  stayBtn.value?.focus()
})

onUnmounted(() => setLock(false))

function requestClose() {
  if (!props.open || guardOpen.value) return
  if (props.guard && props.dirty) {
    guardOpen.value = true
    return
  }
  emit('close', 'clean')
}

function onEscape() {
  if (guardOpen.value) {
    cancelClose()
    return
  }
  requestClose()
}

function cancelClose() {
  guardOpen.value = false
  emit('stay')
  nextTick(() => panel.value?.focus())
}

function discard() {
  guardOpen.value = false
  emit('close', 'discard')
}

function keep() {
  guardOpen.value = false
  emit('draft')
}

defineExpose({ requestClose })
</script>

<style scoped>
.form-modal-mask {
  position: fixed;
  inset: 0;
  z-index: 55;
  display: flex;
  align-items: center;
  justify-content: center;
  padding: 1.25rem 1rem;
  background: rgba(28, 29, 39, 0.42);
}

.form-modal {
  display: flex;
  flex-direction: column;
  width: min(40rem, 100%);
  max-height: min(42rem, calc(100dvh - 2.5rem));
  background: #fff;
  border-radius: 1.15rem;
  box-shadow:
    0 0 0 1px rgba(23, 25, 30, 0.05),
    0 1.4rem 3.2rem rgba(28, 36, 48, 0.18);
  outline: none;
  overflow: hidden;
  animation: form-modal-in 0.32s var(--ease);
}

.form-modal.is-wide { width: min(52rem, 100%); }

.form-modal-head,
.form-modal-foot {
  display: flex;
  align-items: flex-start;
  justify-content: space-between;
  gap: 1rem;
  padding: 1rem 1.15rem;
  background: #fff;
}

.form-modal-head {
  border-bottom: 1px solid var(--line);
  background:
    linear-gradient(180deg, rgba(109, 74, 255, 0.08), transparent 70%),
    #fff;
}

.form-modal-titles { min-width: 0; }
.form-modal-titles h2 {
  margin: 0;
  font-size: 1.12rem;
  letter-spacing: -0.02em;
}
.form-modal-titles p { margin: 0.2rem 0 0; }

.form-modal-x {
  flex: none;
  border: 1px solid var(--line);
  border-radius: 999px;
  background: rgba(255, 255, 255, 0.86);
  color: var(--text);
  font: inherit;
  font-size: 0.8125rem;
  font-weight: 650;
  padding: 0.32rem 0.75rem;
  cursor: pointer;
}
.form-modal-x:hover { background: #fff; }
.form-modal-x:focus-visible,
.form-guard button:focus-visible {
  outline: 2px solid var(--accent);
  outline-offset: 2px;
}

.form-modal-body {
  overflow: auto;
  min-height: 0;
  padding: 1rem 1.15rem 1.15rem;
}

.form-modal-note {
  margin: 0 0 0.85rem;
  padding: 0.55rem 0.75rem;
  border-radius: 0.75rem;
  background: var(--accent-soft);
  color: var(--text);
  font-size: 0.8125rem;
}

.form-modal-foot {
  align-items: center;
  justify-content: flex-end;
  flex-wrap: wrap;
  border-top: 1px solid var(--line);
}

.form-guard-mask {
  position: absolute;
  inset: 0;
  z-index: 2;
  display: flex;
  align-items: center;
  justify-content: center;
  padding: 1rem;
  background: rgba(28, 29, 39, 0.28);
}

.form-guard {
  width: min(26rem, 100%);
  padding: 1.1rem 1.15rem 1rem;
  border-radius: 1rem;
  background: #fff;
  box-shadow: 0 1rem 2.4rem rgba(28, 36, 48, 0.2);
}

.form-guard h3 { margin: 0 0 0.4rem; font-size: 1rem; }
.form-guard p { margin: 0 0 0.45rem; line-height: 1.55; }

.form-guard-actions {
  display: flex;
  flex-wrap: wrap;
  justify-content: flex-end;
  gap: 0.45rem;
  margin-top: 0.85rem;
}

@keyframes form-modal-in {
  from { opacity: 0; transform: translateY(12px) scale(0.985); }
  to { opacity: 1; transform: none; }
}

@media (prefers-reduced-motion: reduce) {
  .form-modal { animation: none; }
}

@media (max-width: 720px) {
  .form-modal-mask { padding: 0.5rem; align-items: flex-end; }
  .form-modal,
  .form-modal.is-wide {
    width: 100%;
    max-height: calc(100dvh - 1rem);
    border-bottom-left-radius: 0;
    border-bottom-right-radius: 0;
  }
  .form-modal :deep(.grid2) { grid-template-columns: 1fr; }
}
</style>
