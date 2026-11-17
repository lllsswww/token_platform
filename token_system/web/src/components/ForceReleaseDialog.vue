<template>
  <div class="dlg-mask fr-mask" data-force-release @mousedown.self="close" @keydown.esc="close">
    <form ref="box" class="dlg dlg-danger fr-dlg" role="alertdialog" aria-modal="true" aria-labelledby="fr-title" tabindex="-1" @submit.prevent="submit">
      <h2 id="fr-title" class="dlg-title">强制释放异常资源</h2>
      <p class="dlg-msg">
        对象：<strong class="mono" data-fr-target>{{ target.id }}</strong>
        <span v-if="plan && target.kind === 'instance'" class="muted tiny">（所属开通任务 <span class="mono">{{ plan.provisioning_id }}</span>）</span>
      </p>

      <p v-if="loading" class="muted" data-fr-loading>正在计算影响范围…</p>
      <div v-else-if="loadError" class="alert err" role="alert" data-fr-load-error>{{ loadError }}</div>

      <template v-if="plan">
        <div v-if="!plan.eligible" class="alert err" role="alert" data-fr-blocked>
          {{ plan.blocked_reason || '这个任务现在不能强制释放。' }}
        </div>
        <template v-else>
          <p v-if="plan.nothing_to_do" class="alert ok" data-fr-nothing>这个任务已经处理完毕，没有需要释放的实例。再次确认只会补发通知。</p>
          <table class="price-table fr-table" data-fr-instances>
            <thead><tr><th>实例</th><th>类型</th><th>状态</th><th>集群</th><th>库存占用</th></tr></thead>
            <tbody>
              <tr v-for="inst in plan.instances" :key="inst.instance_id" data-fr-instance :class="{ off: inst.action !== 'release' }">
                <td class="mono">{{ inst.instance_id }}<div class="muted tiny">{{ inst.sku_name || inst.sku_code }}</div></td>
                <td>{{ resourceTypeLabel(inst.resource_type) }}</td>
                <td>
                  <span class="badge" :class="instanceStatusClass(inst.status)">{{ instanceStatusLabel(inst.status) }}</span>
                  <div v-if="inst.action !== 'release'" class="muted tiny">不再处理</div>
                </td>
                <td class="mono">{{ inst.cluster_ref || '—' }}</td>
                <td>{{ inst.inventory_hold ? '有' : '无' }}</td>
              </tr>
            </tbody>
          </table>
          <ul class="dlg-impact" data-fr-impact>
            <li v-for="line in lines" :key="line">{{ line }}</li>
          </ul>
          <p class="fr-refund" data-fr-refund>不自动退款，由财务走红字流程。</p>

          <label for="fr-reason">原因（至少 {{ FORCE_REASON_MIN }} 个字，会写入审计并告知租户）</label>
          <textarea id="fr-reason" v-model="reason" rows="3" maxlength="300" autocomplete="off" data-fr-reason :disabled="busy"></textarea>
          <p class="dlg-count" :class="{ bad: reasonShort }" data-fr-count>{{ reasonLength(reason) }} / {{ FORCE_REASON_MIN }}</p>

          <label for="fr-ticket">工单号（选填）</label>
          <input id="fr-ticket" v-model="ticket" maxlength="64" autocomplete="off" data-fr-ticket :disabled="busy" />

          <label for="fr-confirm">请输入 <strong class="mono">{{ target.id }}</strong> 以确认</label>
          <input id="fr-confirm" v-model="typed" autocomplete="off" data-fr-confirm :disabled="busy" />
          <p class="muted tiny">提交时会要求再次输入登录密码确认身份。</p>
        </template>
      </template>

      <div v-if="error" class="alert err" role="alert" data-fr-error>
        {{ error.message }}
        <div v-if="error.hint" class="tiny">{{ error.hint }}</div>
        <div v-if="error.requestId" class="tiny mono">请求编号 {{ error.requestId }}</div>
      </div>

      <div class="dlg-actions">
        <button type="button" class="btn secondary" :disabled="busy" data-fr-cancel @click="close">取消</button>
        <button type="submit" class="btn danger" :disabled="!canSubmit" data-fr-submit>{{ busy ? '释放中…' : '强制释放' }}</button>
      </div>
    </form>
  </div>
</template>

<script setup>
import { computed, nextTick, onMounted, ref } from 'vue'
import { api } from '../api'
import { describeError } from '../error-codes'
import {
  FORCE_REASON_MIN, forceBody, forceFormProblem, impactLines, instanceStatusClass, instanceStatusLabel, reasonLength,
} from '../force-release'
import { resourceTypeLabel } from '../provisioning-view'

// target: { kind: 'job' | 'instance', id }. Emits `done` with the server's
// answer after a successful release and `close` when the operator walks away.
const props = defineProps({
  target: { type: Object, required: true },
})
const emit = defineEmits(['close', 'done'])

const box = ref(null)
const plan = ref(null)
const loading = ref(true)
const loadError = ref('')
const busy = ref(false)
const error = ref(null)
const reason = ref('')
const ticket = ref('')
const typed = ref('')

const lines = computed(() => impactLines(plan.value))
const reasonShort = computed(() => reasonLength(reason.value) < FORCE_REASON_MIN)
const problem = computed(() => forceFormProblem({ reason: reason.value, ticket: ticket.value, confirm: typed.value, expected: props.target.id }))
const canSubmit = computed(() => !!plan.value?.eligible && !busy.value && !problem.value)

function close() {
  if (!busy.value) emit('close')
}

async function submit() {
  if (!canSubmit.value) return
  busy.value = true
  error.value = null
  try {
    const out = await api.forceRelease(props.target.kind, props.target.id, forceBody({ reason: reason.value, ticket: ticket.value, confirm: typed.value }))
    emit('done', out)
  } catch (e) {
    if (e?.cancelled) {
      // the password dialog was dismissed: nothing was sent
      error.value = null
    } else {
      error.value = describeError(e, '强制释放失败')
    }
  } finally {
    busy.value = false
  }
}

onMounted(async () => {
  await nextTick()
  box.value?.focus()
  try {
    plan.value = await api.previewForceRelease(props.target.kind, props.target.id)
  } catch (e) {
    loadError.value = describeError(e, '读取影响范围失败').message
  } finally {
    loading.value = false
  }
})
</script>
