<template>
  <section class="hero-row">
    <article class="hero-card">
      <div class="stat-kicker">在售单品</div>
      <div class="hero-money">{{ loading ? '…' : shelf.onSale.length }}</div>
      <p class="muted tiny">按 GPU、存储、网络分开买。这里只显示已经发布的价格。</p>
    </article>
    <article class="hero-card">
      <div class="stat-kicker">在售套餐</div>
      <div class="hero-money">{{ loading ? '…' : shelf.onSaleBundles.length }}</div>
      <p class="muted tiny">想一次配齐，直接选一套。里面的商品会一起开通。</p>
    </article>
    <article class="hero-card">
      <div class="stat-kicker">自动搭配</div>
      <div class="hero-money">{{ loading ? '…' : shelf.hintCount }}</div>
      <p class="muted tiny">{{ shelf.pairHint }}</p>
    </article>
  </section>
</template>

<script setup>
// The three summary cards on top of the shelf. `shelf` is useCatalogShelf().
defineProps({
  loading: { type: Boolean, default: false },
  shelf: { type: Object, required: true },
})
</script>
