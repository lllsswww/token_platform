<template>
  <div class="shell">
    <header class="topbar">
      <div class="brand">Token 网关运维</div>
      <nav class="nav">
        <router-link to="/channels">渠道</router-link>
        <router-link to="/routes">映射</router-link>
        <router-link to="/tenants">租户</router-link>
        <router-link to="/tokens">Token</router-link>
        <router-link to="/playground">试调用</router-link>
      </nav>
    </header>
    <router-view />
  </div>
</template>
