<template>
  <Teleport to="body">
    <div v-if="drafts.length && !hidden" class="draft-dock" data-draft-dock>
      <div v-if="expanded" class="draft-dock-panel" data-draft-panel>
        <div class="draft-dock-head">
          <strong>未完成草稿</strong>
          <button class="btn link" type="button" @click="expanded = false">收起</button>
        </div>
        <ul>
          <li v-for="item in drafts" :key="item.slot">
            <div class="draft-dock-copy">
              <span class="draft-dock-title">{{ item.title }}</span>
              <span v-if="item.hint" class="muted tiny">{{ item.hint }}</span>
              <span class="muted tiny">{{ draftAge(item.savedAt) }}</span>
            </div>
            <div class="draft-dock-row-actions">
              <button class="btn btn-sm" type="button" data-draft-resume @click="resume(item)">继续编辑</button>
              <button class="btn secondary btn-sm" type="button" data-draft-drop @click="$emit('drop', item)">丢弃</button>
            </div>
          </li>
        </ul>
      </div>
      <button
        class="draft-dock-toggle"
        type="button"
        data-draft-toggle
        :aria-expanded="expanded"
        @click="expanded = !expanded"
      >
        <span>未完成草稿</span>
        <span class="draft-dock-count">{{ drafts.length }}</span>
      </button>
    </div>
  </Teleport>
</template>

<script setup>
import { ref, watch } from 'vue'
import { draftAge } from '../composables/formDraft'

const props = defineProps({
  drafts: { type: Array, default: () => [] },
  hidden: { type: Boolean, default: false },
})

const emit = defineEmits(['open', 'drop'])

const expanded = ref(false)

watch(() => props.drafts.length, (n) => {
  if (!n) expanded.value = false
})

watch(() => props.hidden, (hidden) => {
  if (hidden) expanded.value = false
})

function resume(item) {
  expanded.value = false
  emit('open', item)
}
</script>

<style scoped>
.draft-dock {
  position: fixed;
  right: 1.25rem;
  bottom: 1.25rem;
  z-index: 45;
  display: flex;
  flex-direction: column;
  align-items: flex-end;
  gap: 0.55rem;
  max-width: min(22rem, calc(100vw - 1.5rem));
}

.draft-dock-toggle {
  display: inline-flex;
  align-items: center;
  gap: 0.45rem;
  border: 0;
  border-radius: 999px;
  padding: 0.62rem 0.85rem 0.62rem 1rem;
  background: var(--text);
  color: #fff;
  font: inherit;
  font-weight: 650;
  cursor: pointer;
  box-shadow: 0 0.7rem 1.6rem rgba(28, 36, 48, 0.22);
}
.draft-dock-toggle:hover { transform: translateY(-1px); }
.draft-dock-toggle:active { transform: scale(0.98); }
.draft-dock-toggle:focus-visible {
  outline: 2px solid var(--accent);
  outline-offset: 3px;
}

.draft-dock-count {
  min-width: 1.25rem;
  padding: 0.05rem 0.4rem;
  border-radius: 999px;
  background: #fff;
  color: var(--text);
  font-size: 0.75rem;
  font-variant-numeric: tabular-nums;
  text-align: center;
}

.draft-dock-panel {
  width: min(22rem, calc(100vw - 1.5rem));
  padding: 0.75rem 0.8rem 0.4rem;
  border-radius: 1rem;
  background: #fff;
  box-shadow:
    0 0 0 1px rgba(23, 25, 30, 0.05),
    0 1rem 2.2rem rgba(28, 36, 48, 0.16);
}

.draft-dock-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 0.5rem;
  margin-bottom: 0.25rem;
}

.draft-dock-panel ul {
  list-style: none;
  margin: 0;
  padding: 0;
}

.draft-dock-panel li {
  display: flex;
  flex-direction: column;
  gap: 0.45rem;
  padding: 0.65rem 0;
  border-top: 1px solid var(--line);
}

.draft-dock-copy { display: flex; flex-direction: column; min-width: 0; }
.draft-dock-title { font-weight: 650; }
.draft-dock-copy .tiny {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.draft-dock-row-actions { display: flex; justify-content: flex-end; gap: 0.4rem; }
</style>
