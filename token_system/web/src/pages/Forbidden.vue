<template>
  <section class="card empty-board">
    <h1>没有权限</h1>
    <p class="lead">当前账号缺少打开「{{ from }}」所需的能力码。不会自动跳到其它模块。</p>
    <button class="btn" type="button" @click="goHome">回工作台</button>
  </section>
</template>

<script setup>
import { computed } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { firstAllowedPath } from '../ui-registry'
import { hasAny } from '../auth'

const route = useRoute()
const router = useRouter()
const from = computed(() => route.query.from || '该页面')

function goHome() {
  router.replace(firstAllowedPath(hasAny))
}
</script>
