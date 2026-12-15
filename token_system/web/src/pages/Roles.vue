<template>
  <div v-if="canWrite" class="toolbar">
    <div class="kind-switch" role="tablist" aria-label="角色页面">
      <button type="button" role="tab" :aria-selected="panel !== 'caps'" :class="{ 'is-on': panel !== 'caps' }" @click="panel = 'roles'">角色</button>
      <button type="button" role="tab" :aria-selected="panel === 'caps'" :class="{ 'is-on': panel === 'caps' }" @click="panel = 'caps'">能力映射</button>
    </div>
  </div>
  <CapabilityMap v-if="canWrite && panel === 'caps'" />
  <section v-else class="card">
    <div v-if="error" class="alert err">{{ error }}</div>

    <div class="toolbar">
      <Can cap="iam.write">
        <button class="btn" type="button" @click="startCreate">新建角色</button>
      </Can>
    </div>

    <DraftFormModal
      :track="record"
      :open="editing"
      title="新建角色"
      subtitle="保存后在本页「能力映射」里勾选这个角色能用的能力码。"
      label="角色"
      :dirty="recordDirty"
      :resumed="formResumed"
    >
    <form class="inset-form" @submit.prevent="save">
      <div class="grid2">
        <div>
          <label>code（稳定英文码）</label>
          <input v-model="form.code" required placeholder="ops_readonly" class="mono" />
        </div>
        <div>
          <label>名称</label>
          <input v-model="form.name" required placeholder="运维只读" />
        </div>
      </div>
      <div class="actions" style="margin-top: 14px;">
        <button class="btn secondary" type="button" @click="record.askClose()">取消</button>
        <button class="btn" type="submit" :disabled="saving">保存</button>
      </div>
    </form>
    </DraftFormModal>

    <table>
      <thead>
        <tr>
          <th>角色</th>
          <th>给谁</th>
          <th>范围</th>
          <th>绑定用户</th>
          <th v-if="canWrite">操作</th>
        </tr>
      </thead>
      <tbody>
        <tr v-if="items.length === 0">
          <td :colspan="canWrite ? 5 : 4" class="muted">还没有角色</td>
        </tr>
        <tr v-for="item in items" :key="item.id">
          <td>
            <div>{{ item.name }}</div>
            <div class="mono muted tiny">{{ item.code }}</div>
            <div class="muted tiny">{{ hintFor(item.code).summary }}</div>
          </td>
          <td>{{ hintFor(item.code).audience }}</td>
          <td><span class="badge" :class="item.status === 'active' ? 'on' : 'off'">{{ hintFor(item.code).scope }}</span></td>
          <td>{{ item.user_count || 0 }}</td>
          <td v-if="canWrite">
            <button
              class="btn link"
              type="button"
              :disabled="item.user_count > 0"
              @click="remove(item)"
            >{{ item.user_count > 0 ? '仍有用户' : '删除' }}</button>
          </td>
        </tr>
      </tbody>
    </table>
    <DraftDock :drafts="formDrafts" :hidden="formAnyOpen" @open="pageDraft.resume" @drop="pageDraft.drop" />
  </section>
</template>

<script setup>
import { computed, onMounted, reactive, ref } from 'vue'
import { api } from '../api'
import { hasCap } from '../auth'
import Can from '../components/Can.vue'
import DraftDock from '../components/DraftDock.vue'
import DraftFormModal from '../components/DraftFormModal.vue'
import { useDraftPage } from '../composables/formDraft'
import { hintFor } from '../role-hints'
import CapabilityMap from './CapabilityMap.vue'
import { useConfirm } from '../composables/useConfirm'
import { useToast } from '../composables/useToast'

const { ask: askConfirm } = useConfirm()
const toast = useToast()

const items = ref([])
const error = ref('')
const editing = ref(false)
const saving = ref(false)
const canWrite = computed(() => hasCap('iam.write'))
const panel = ref('roles')
const form = reactive({ code: '', name: '' })
const pageDraft = useDraftPage('roles')
const formDrafts = pageDraft.drafts
const formResumed = pageDraft.resumed
const formAnyOpen = pageDraft.anyOpen
const record = pageDraft.track({
  kind: 'role',
  open: editing,
  slot: () => 'role:new',
  payload: () => ({ code: form.code, name: form.name }),
  title: () => '新建角色',
  hint: () => form.name || form.code || '',
  apply(payload) {
    form.code = payload.code || ''
    form.name = payload.name || ''
  },
})
const recordDirty = record.dirty

async function load() {
  const data = await api.listRoles()
  items.value = data.items || []
}

function startCreate() {
  record.openFresh(() => {
    form.code = ''
    form.name = ''
  })
}

async function save() {
  saving.value = true
  try {
    await api.createRole({ code: form.code, name: form.name, status: 'active' })
    record.settle()
    editing.value = false
    toast.success('已创建，可在本页「能力映射」里勾选能力码')
    await load()
  } catch (e) {
    toast.error(e)
  } finally {
    saving.value = false
  }
}

async function remove(item) {
  const ok = await askConfirm({
    level: 'danger',
    title: '删除角色',
    message: `删除角色「${item.code}」${item.name ? `（${item.name}）` : ''}。`,
    impact: ['仍有账号持有该角色时不能删除', '该角色的能力映射会一并删除，不能撤销'],
    expect: String(item.code),
    confirmText: '确认删除',
  })
  if (!ok) return
  try {
    await api.deleteRole(item.id)
    toast.success('已删除')
    await load()
  } catch (e) {
    toast.error(e)
  }
}

onMounted(async () => {
  try { await load() } catch (e) { error.value = e.message }
})
</script>
