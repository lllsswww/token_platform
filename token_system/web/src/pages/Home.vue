<template>
  <section class="card empty-board">
    <h1>工作台</h1>
    <p v-if="menuCount" class="lead">你好，{{ session.user?.name }}。当前范围：{{ scope }}。从上方进入有权限的模块。</p>
    <p v-else class="lead">当前账号没有可显示的菜单。请联系管理员勾选能力码后重新登录。</p>
  </section>
</template>

<script setup>
import { computed } from 'vue'
import { session, hasAny, scopeLabel } from '../auth'
import { registry } from '../ui-registry'

const menuCount = computed(() => registry.filter((p) => p.menu && hasAny(p.caps)).length)
const scope = computed(() => scopeLabel())
</script>
