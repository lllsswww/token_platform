<template>
  <section class="card">
    <p class="lead tight">套餐把多个 SKU 组合在一起。绑定提示来自规则表，不是文案写死。结算价仍只认已发布的价格版本，套餐上的展示价仅供对照。</p>
    <div v-if="error" class="alert err">{{ error }}</div>
    <div v-if="notice" class="alert ok">{{ notice }}</div>

    <Can cap="bundle.write">
      <div class="toolbar">
        <button class="btn" type="button" @click="startCreate">新建套餐</button>
      </div>
      <form v-if="editing" class="inset-form" @submit.prevent="save">
        <div class="grid2">
          <div>
            <label>名称</label>
            <input v-model="form.name" required placeholder="GPU 工作站" />
          </div>
          <div>
            <label>状态</label>
            <select v-model="form.status">
              <option value="on_sale">在售</option>
              <option value="off_sale">下架</option>
            </select>
          </div>
        </div>
        <p class="muted tiny" style="margin-top:10px;">勾选要包含的 SKU。下单时会再按 must_bind 补齐网络和存储。</p>
        <div class="check-grid" style="margin-top:12px;">
          <label v-for="sku in skus" :key="sku.id" class="check">
            <input v-model="form.sku_ids" type="checkbox" :value="sku.id" />
            <span>{{ sku.name }}</span>
            <span class="mono muted">{{ sku.sku_code }}</span>
          </label>
        </div>
        <div class="actions" style="margin-top:14px;">
          <button class="btn secondary" type="button" @click="editing = false">取消</button>
          <button class="btn" type="submit" :disabled="saving">保存</button>
        </div>
      </form>
    </Can>

    <div v-if="!shown.length && !editing" class="empty-board" style="padding:28px 8px;">
      <p class="lead">还没有套餐。预置的「GPU 工作站」会在首次启动时写入。</p>
    </div>

    <div class="sku-grid">
      <article v-for="item in shown" :key="item.id" class="sku-card">
        <header class="sku-card-head">
          <div>
            <div class="account-name">{{ item.name }}</div>
            <div class="muted tiny">{{ item.bundle_type }} · {{ item.duration_months ? item.duration_months + ' 个月' : '不限时长' }}</div>
          </div>
          <span class="badge" :class="item.status === 'on_sale' ? 'on' : 'off'">{{ item.status === 'on_sale' ? '在售' : '下架' }}</span>
        </header>
        <ul class="step-list">
          <li v-for="it in item.items" :key="it.sku_code">
            <strong>{{ it.sku_name || it.sku_code }}</strong>
            <p class="muted tiny">{{ it.resource_type }} × {{ it.quantity }}</p>
          </li>
        </ul>
        <div v-for="h in item.bind_hints" :key="h.target_sku_code" class="hint-chip">{{ h.hint }}</div>
        <div class="actions" style="justify-content:flex-start;">
          <Can cap="order.write">
            <button class="btn btn-sm" type="button" :disabled="busy === item.id || item.status !== 'on_sale'" @click="orderBundle(item)">购买套餐</button>
          </Can>
        </div>
      </article>
    </div>
  </section>
</template>

<script setup>
import { computed, onMounted, reactive, ref } from 'vue'
import { useRouter } from 'vue-router'
import { api } from '../api'
import { hasCap, session } from '../auth'
import Can from '../components/Can.vue'

const router = useRouter()
const items = ref([])
const skus = ref([])
const error = ref('')
const notice = ref('')
const editing = ref(false)
const saving = ref(false)
const busy = ref(0)
const form = reactive({ name: '', status: 'on_sale', sku_ids: [] })
const portal = computed(() => session.data_scope?.type === 'tenant')
const shown = computed(() => (portal.value ? items.value.filter((x) => x.status === 'on_sale') : items.value))

async function reload() {
  error.value = ''
  try {
    const [b, s] = await Promise.all([api.listBundles(), api.listSKUs()])
    items.value = b.items || []
    skus.value = (s.items || []).filter((x) => x.resource_type !== 'token')
  } catch (e) {
    error.value = e.message
  }
}

function startCreate() {
  Object.assign(form, { name: '', status: 'on_sale', sku_ids: [] })
  editing.value = true
}

async function save() {
  saving.value = true
  error.value = ''
  try {
    await api.createBundle({
      name: form.name,
      status: form.status,
      items: form.sku_ids.map((id) => ({ sku_id: id, quantity: '1' })),
    })
    editing.value = false
    notice.value = '套餐已保存'
    await reload()
  } catch (e) {
    error.value = e.message
  } finally {
    saving.value = false
  }
}

async function orderBundle(item) {
  let lines = '购买「' + item.name + '」？'
  try {
    const data = await api.previewPlan('bundle_id=' + item.id)
    const names = (data.items || []).map((x) => x.name || x.sku_code).join('、')
    const total = (data.items || []).reduce((n, x) => n + Number(x.amount || 0), 0)
    lines = `购买「${item.name}」将开通：${names}。应付 ${total.toFixed(2)}（按量项为 0）。确认创建订单？`
  } catch (e) {
    error.value = e.message
    return
  }
  if (!window.confirm(lines)) return
  busy.value = item.id
  error.value = ''
  try {
    let tenant_id = session.data_scope?.tenant_id
    if (!tenant_id && hasCap('tenant.read')) {
      const list = (await api.listTenants()).items || []
      tenant_id = list[0]?.id
    }
    if (!tenant_id) {
      error.value = '请先选择租户。'
      return
    }
    const row = await api.createOrder({ tenant_id, bundle_id: item.id })
    notice.value = `已创建 ${row.order_no}。请在订单页完成支付。`
    router.push('/orders')
  } catch (e) {
    error.value = e.message
  } finally {
    busy.value = 0
  }
}

onMounted(reload)
</script>
