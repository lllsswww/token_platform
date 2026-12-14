<template>
  <section class="card">
    <h2 class="section-label">我的登录记录</h2>
    <p class="muted tiny">这里是你自己的账号最近的登录和注册记录，包括失败的尝试。看到不是你本人的尝试，请尽快修改密码。</p>
    <LoginLogPanel />
  </section>
</template>

<script setup>
import LoginLogPanel from '../components/LoginLogPanel.vue'
</script>
