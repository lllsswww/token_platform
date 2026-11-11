<template>
  <PortalShop v-if="portal" />
  <ConsoleCatalog v-else />
</template>

<script setup>
// /catalog is one URL for two audiences, told apart by the session (tenant
// scope = customer shop, otherwise the console shelf). Each side is its own
// component; this page only picks one. Both are imported statically on
// purpose: the route chunk is small, and a second lazy hop would add a
// network round trip before the first paint.
import { computed } from 'vue'
import { session } from '../auth'
import ConsoleCatalog from './ConsoleCatalog.vue'
import PortalShop from './PortalShop.vue'

const portal = computed(() => session.data_scope?.type === 'tenant')
</script>
