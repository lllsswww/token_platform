<template>
  <div v-if="co.checkout" class="checkout-mask" @click.self="co.close()">
    <section class="card checkout-panel" role="dialog" aria-modal="true" :aria-label="co.title">
      <h2 class="section-label" style="margin-top:0;">{{ co.title }}</h2>
      <p class="muted tiny">按量的部分这次应付是 0，用了再扣。包月费用已经算在下面：支付后入账，开通时扣回这一笔，不会从原来的余额再扣一次。必须一起开通的网络和存储会自动加进来。</p>
      <p v-if="co.bindNote" class="muted tiny" data-bind-note>{{ co.bindNote }}</p>
      <div v-if="canPickTenant" style="margin:12px 0;">
        <label>开通到哪个租户</label>
        <TenantSelect v-model="tenant" :tenants="tenants" required placeholder="选择租户" />
      </div>
      <CatalogOrderPreview
        :rows="co.preview"
        :loading="co.previewLoading"
        :error="co.previewError"
        loading-style="margin-top:12px;"
      />
      <div class="sku-price" style="font-size:22px;">应付 {{ formatMoney(co.previewTotal) }}</div>
      <p class="muted tiny">确认后生成订单。支付和关闭在订单里完成，付完才会开通。</p>
      <div class="actions" style="margin-top:16px;">
        <button class="btn secondary" type="button" @click="co.close()">返回</button>
        <button class="btn" type="button" :disabled="co.previewLoading || !!co.previewError || co.submitting || !co.preview.length" @click="co.placeOrder()">创建订单</button>
      </div>
    </section>
  </div>
</template>

<script setup>
import { computed } from 'vue'
import CatalogOrderPreview from './CatalogOrderPreview.vue'
import TenantSelect from './TenantSelect.vue'
import { formatMoney } from '../catalog-util'

// The order dialog for one SKU or one bundle. `co` is useCatalogCheckout();
// the tenant picked here is written back through `co.tenant`.
const props = defineProps({
  co: { type: Object, required: true },
  canPickTenant: { type: Boolean, default: false },
  tenants: { type: Array, default: () => [] },
})
const tenant = computed({
  get: () => props.co.tenant,
  set: (v) => props.co.setTenant(v),
})
</script>
