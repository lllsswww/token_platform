<template>
  <section class="card">
    <p class="lead tight">这些邀请发给当前登录账号。选「是」会成为该企业的子账号，费用记在企业主账号上；选「否」留在当前账号。打开链接不会自动加入。</p>
    <div v-if="error" class="alert err">{{ error }}</div>
    <div v-if="notice" class="alert ok">{{ notice }}</div>
    <div v-if="codeHint" class="alert ok">{{ codeHint }}</div>
    <div class="table-wrap">
      <table class="data">
        <thead>
          <tr>
            <th>企业</th>
            <th>邀请对象</th>
            <th>到期</th>
            <th>操作</th>
          </tr>
        </thead>
        <tbody>
          <tr v-for="item in items" :key="item.id">
            <td>{{ item.tenant_name || ('企业 #' + item.tenant_id) }}</td>
            <td>{{ targetText(item) }}</td>
            <td class="muted">{{ formatTime(item.expire_at) }}</td>
            <td>
              <template v-if="item.user_id">
                <button class="btn link" type="button" :disabled="saving" @click="answer(item, true)">是</button>
                <button class="btn link" type="button" :disabled="saving" @click="answer(item, false)">否</button>
              </template>
              <span v-else class="muted tiny">旧邀请，仍走原来的加入链接</span>
            </td>
          </tr>
          <tr v-if="!items.length">
            <td colspan="4" class="muted">没有待处理邀请</td>
          </tr>
        </tbody>
      </table>
    </div>
  </section>
</template>

<script setup>
import { onMounted, ref } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { api } from '../api'
import { applyIdentity } from '../auth'

const route = useRoute()
const router = useRouter()
const items = ref([])
const error = ref('')
const notice = ref('')
const codeHint = ref('')
const saving = ref(false)

function targetText(item) {
  if (item.phone) return item.phone
  if (item.email) return `${item.email} · 旧邀请`
  return item.user_id ? '当前账号' : '旧邀请'
}

function formatTime(v) {
  if (!v) return '—'
  return String(v).replace('T', ' ').slice(0, 16)
}

function explain(e) {
  if (e.code === 'BINDING_HELD') return '这个账号还绑定在其他企业。先解除原绑定，再接受邀请。'
  if (e.code === 'INVITE_REVOKED') return '邀请已撤销。'
  if (e.code === 'INVITE_DECLINED') return '邀请已拒绝。'
  if (e.code === 'INVITE_USED') return '邀请已经接受。'
  if (e.code === 'INVITE_EXPIRED') return '邀请已过期。请让管理员重新发送。'
  if (e.code === 'INVITE_NOT_YOURS') return '这条邀请不属于当前登录账号。'
  return e.message
}

async function load() {
  const data = await api.listMyInvites()
  items.value = data.items || []
}

async function answer(item, yes) {
  saving.value = true
  error.value = ''
  notice.value = ''
  try {
    if (yes) {
      const data = await api.acceptInvite({ id: item.id })
      if (data.capabilities) applyIdentity(data)
      else applyIdentity(await api.me())
      router.replace('/home')
      return
    }
    await api.declineInvite({ id: item.id })
    notice.value = '已拒绝'
    await load()
  } catch (e) {
    error.value = explain(e)
    await load().catch(() => {})
  } finally {
    saving.value = false
  }
}

onMounted(async () => {
  try {
    await load()
    const code = typeof route.query.code === 'string' ? route.query.code.trim() : ''
    if (code) codeHint.value = '请在下面选择是否加入。打开链接不会自动加入。'
  } catch (e) {
    error.value = explain(e)
  }
})
</script>
