<template>
  <AdminDashboard v-if="!tenantPortal" />
  <PortalDashboard v-else />
</template>

<script setup>
import { computed } from 'vue'
import { session } from '../auth'
import AdminDashboard from './AdminDashboard.vue'
import PortalDashboard from './PortalDashboard.vue'

const tenantPortal = computed(() => session.data_scope?.type === 'tenant')
</script>
