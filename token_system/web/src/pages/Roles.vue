<template>
  <section class="card">
    <div v-if="error" class="alert err">{{ error }}</div>
    <div v-if="notice" class="alert ok">{{ notice }}</div>

    <div class="toolbar">
      <Can cap="iam.write">
        <button class="btn" type="button" @click="startCreate">新建角色</button>
      </Can>
    </div>

    <form v-if="editing" class="inset-form" @submit.prevent="save">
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
        <button class="btn secondary" type="button" @click="editing = false">取消</button>
        <button class="btn" type="submit" :disabled="saving">保存</button>
      </div>
    </form>

    <table>
      <thead>
        <tr>
          <th>code</th>
          <th>名称</th>
          <th>状态</th>
          <th>绑定用户</th>
          <th v-if="canWrite">操作</th>
        </tr>
      </thead>
      <tbody>
        <tr v-if="items.length === 0">
          <td :colspan="canWrite ? 5 : 4" class="muted">还没有角色</td>
        </tr>
        <tr v-for="item in items" :key="item.id">
          <td class="mono">{{ item.code }}</td>
          <td>{{ item.name }}</td>
          <td><span class="badge" :class="item.status === 'active' ? 'on' : 'off'">{{ item.status }}</span></td>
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
  </section>
</template>

<script setup>
import { computed, onMounted, reactive, ref } from 'vue'
import { api } from '../api'
import { hasCap } from '../auth'
import Can from '../components/Can.vue'

const items = ref([])
const error = ref('')
const notice = ref('')
const editing = ref(false)
const saving = ref(false)
const canWrite = computed(() => hasCap('iam.write'))
const form = reactive({ code: '', name: '' })

async function load() {
  const data = await api.listRoles()
  items.value = data.items || []
}

function startCreate() {
  notice.value = ''
  form.code = ''
  form.name = ''
  editing.value = true
}

async function save() {
  saving.value = true
  error.value = ''
  notice.value = ''
  try {
    await api.createRole({ code: form.code, name: form.name, status: 'active' })
    editing.value = false
    notice.value = '已创建，可到「能力映射」勾选能力码'
    await load()
  } catch (e) {
    error.value = e.message
  } finally {
    saving.value = false
  }
}

async function remove(item) {
  if (!confirm(`删除角色「${item.code}」？`)) return
  error.value = ''
  notice.value = ''
  try {
    await api.deleteRole(item.id)
    notice.value = '已删除'
    await load()
  } catch (e) {
    error.value = e.message
  }
}

onMounted(async () => {
  try { await load() } catch (e) { error.value = e.message }
})
</script>
