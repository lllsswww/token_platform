<template>
  <span class="psp-mark" :title="title" aria-hidden="true">
    <svg viewBox="0 0 24 24">
      <rect width="24" height="24" rx="6" :fill="meta.color" />
      <text
        x="12"
        y="16.2"
        text-anchor="middle"
        fill="#fff"
        :font-size="meta.glyph.length > 1 ? 11 : 12"
        font-weight="700"
        font-family="PingFang SC, Microsoft YaHei, Noto Sans SC, sans-serif"
      >{{ meta.glyph }}</text>
    </svg>
  </span>
</template>

<script setup>
import { computed } from 'vue'

const marks = {
  bailian: { glyph: '百', color: '#FF6A00', title: '阿里云百炼' },
  qianfan: { glyph: '千', color: '#2932E1', title: '百度千帆' },
  ark: { glyph: '舟', color: '#1664FF', title: '火山方舟' },
  hunyuan: { glyph: '混', color: '#0052D9', title: '腾讯云混元' },
  pangu: { glyph: '盘', color: '#CF0A2C', title: '华为云盘古' },
  zhipu: { glyph: '智', color: '#3855E5', title: '智谱 AI' },
  deepseek: { glyph: 'D', color: '#4D6BFE', title: 'DeepSeek' },
  kimi: { glyph: 'K', color: '#111111', title: 'Kimi' },
  siliconflow: { glyph: '硅', color: '#0F766E', title: '硅基流动' },
  anthropic: { glyph: 'C', color: '#C96442', title: 'Claude · 内部协议转换' },
  gemini: { glyph: 'G', color: '#1A73E8', title: 'Gemini · 内部协议转换' },
  dashscope_native: { glyph: '原', color: '#FF6A00', title: '通义原生 · 内部协议转换' },
}

const props = defineProps({
  code: { type: String, default: '' },
})

const key = computed(() => String(props.code || '').trim().toLowerCase())
const meta = computed(() => marks[key.value] || {
  glyph: (key.value.slice(0, 1) || '?').toUpperCase(),
  color: '#8A93A0',
  title: key.value,
})
const title = computed(() => meta.value.title)
</script>
