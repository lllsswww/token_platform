<template>
  <section class="card guide-shell">
    <div class="guide-tabs" role="tablist">
      <button
        v-for="tab in tabs"
        :key="tab.id"
        type="button"
        role="tab"
        :aria-selected="activeTab === tab.id"
        :class="{ on: activeTab === tab.id }"
        @click="openTab(tab.id)"
      >{{ tab.label }}</button>
    </div>
    <div class="guide-split">
      <nav class="guide-nav" :aria-label="currentTab.label">
        <button
          v-for="cat in currentCats"
          :key="cat.id"
          type="button"
          :class="{ on: activeCat === cat.id }"
          :aria-current="activeCat === cat.id ? 'true' : undefined"
          @click="activeCat = cat.id"
        >{{ cat.label }}</button>
      </nav>
      <div class="guide-pane">
        <template v-if="activeCat === 'access'">
    <p class="lead tight">用本平台网关地址和签发的 <span class="mono">sk-</span> Key 调用。协议是 HTTP POST + JSON，兼容 OpenAI。上游渠道地址和上游密钥不要写进客户端。</p>
    <table class="data">
      <tbody>
        <tr><th>网关 Base URL</th><td class="mono">{{ baseURL }}</td></tr>
        <tr><th>鉴权</th><td><span class="mono">Authorization: Bearer sk-...</span>。Key 在签发时只显示一次。</td></tr>
        <tr><th>内容类型</th><td class="mono">Content-Type: application/json</td></tr>
        <tr><th>对话</th><td class="mono">POST /v1/chat/completions</td></tr>
        <tr><th>补全</th><td class="mono">POST /v1/completions</td></tr>
        <tr><th>向量</th><td class="mono">POST /v1/embeddings</td></tr>
        <tr><th>图像</th><td class="mono">POST /v1/images/generations</td></tr>
        <tr><th>视频</th><td class="mono">POST /v1/videos ，查询 GET /v1/videos/{id}</td></tr>
        <tr><th>语音</th><td class="mono">POST /v1/audio/speech</td></tr>
        <tr><th>模型列表</th><td class="mono">GET /v1/models</td></tr>
      </tbody>
    </table>
    <p class="muted tiny">支持非流式一次返回，以及对话、补全的 SSE 流式。<span class="mono">tools</span> 会原样转发给上游，是否生效取决于上游模型。向量接口不接受 <span class="mono">stream</span>。</p>
        </template>

        <template v-else-if="activeCat === 'params'">
    <h2 class="section-label">请求参数</h2>
    <table class="data">
      <thead>
        <tr><th>参数</th><th>适用</th><th>说明</th></tr>
      </thead>
      <tbody>
        <tr><td class="mono">model</td><td>全部</td><td>必填。对外模型名，须已路由且当前 Key 有权调用。<span class="mono">GET /v1/models</span> 返回当前 Key 可见的名称。</td></tr>
        <tr><td class="mono">messages</td><td>对话</td><td>必填。数组，元素含 <span class="mono">role</span>（system / user / assistant）和 <span class="mono">content</span>。</td></tr>
        <tr><td class="mono">prompt</td><td>补全</td><td>必填。字符串或字符串数组。不要同时传 <span class="mono">messages</span>。</td></tr>
        <tr><td class="mono">input</td><td>向量</td><td>必填。字符串或字符串数组。</td></tr>
        <tr><td class="mono">temperature</td><td>对话、补全</td><td>采样温度，数字。不传则由上游默认。</td></tr>
        <tr><td class="mono">top_p</td><td>对话、补全</td><td>核采样，数字。</td></tr>
        <tr><td class="mono">max_tokens</td><td>对话、补全</td><td>生成上限，整数。对话也接受 <span class="mono">max_completion_tokens</span>。</td></tr>
        <tr><td class="mono">stream</td><td>对话、补全</td><td>布尔。true 时响应为 <span class="mono">text/event-stream</span>。向量接口不要传。</td></tr>
        <tr><td class="mono">tools</td><td>对话</td><td>可选数组，转发给上游。向量接口不要传。</td></tr>
        <tr><td class="mono">prompt</td><td>图像、视频</td><td>必填。图像不超过 800 个字符。不接受 seed、negative_prompt。</td></tr>
        <tr><td class="mono">n / size</td><td>图像</td><td>n 为张数，缺省按 1 张。size 用比例：1:1、3:2、4:3、16:9、9:16、3:4、21:9。</td></tr>
        <tr><td class="mono">image_urls</td><td>图像</td><td>可选。最多 10 个公网 http(s) 地址，不接受 data URL。</td></tr>
        <tr><td class="mono">input</td><td>语音</td><td>必填字符串。当前没有厂商适配时返回 501，不会转到对话接口。</td></tr>
      </tbody>
    </table>
        </template>

        <template v-else-if="activeCat === 'example'">
    <h2 class="section-label">调用示例</h2>
    <p class="muted tiny">把 <span class="mono">sk-xxxxxxxxxxxxxxxxxxxx</span> 换成签发时的完整 Key，把 <span class="mono">model-name</span> 换成 <span class="mono">GET /v1/models</span> 里的名称。下面的地址已换成当前网关。</p>
    <div class="toolbar">
      <button v-for="item in protocols" :key="item.id" class="btn secondary btn-sm" :class="{ 'is-on': protocol === item.id }" type="button" @click="protocol = item.id">{{ item.label }}</button>
    </div>
    <div class="toolbar">
      <button v-for="item in languages" :key="item.id" class="btn secondary btn-sm" :class="{ 'is-on': lang === item.id }" type="button" @click="lang = item.id">{{ item.label }}</button>
      <label v-if="protocol !== 'embeddings' && lang !== 'http'" class="check">
        <input v-model="stream" type="checkbox" />
        流式 SSE
      </label>
      <button class="btn secondary btn-sm" type="button" @click="copySnippet">{{ copied ? '已复制' : '复制示例' }}</button>
    </div>
    <pre class="doc-code">{{ snippet }}</pre>
        </template>

        <template v-else-if="activeCat === 'media'">
    <h2 class="section-label">图像</h2>
    <p class="muted tiny">同步返回。成功体是 <span class="mono">{ created, data: [{ url }] }</span>。即梦渠道在网关内提交并每 2 秒查询，直到出图或超时。按输出张数冻结和结算，没有按张定价时返回 <span class="mono">PRICE_UNAVAILABLE</span>。</p>
    <pre class="doc-code">curl {{ baseURL }}/images/generations \
  -H "Authorization: Bearer sk-xxxxxxxxxxxxxxxxxxxx" \
  -H "Content-Type: application/json" \
  -d '{"model":"model-name","prompt":"雨后的城市街景","n":1,"size":"3:2"}'</pre>
    <h2 class="section-label">视频</h2>
    <p class="muted tiny">提交 <span class="mono">POST /v1/videos</span>，用返回的 id 调 <span class="mono">GET /v1/videos/{id}</span>。还没有视频厂商适配时返回 501 <span class="mono">VIDEO_ADAPTER_UNAVAILABLE</span>，请求不会转发。</p>
    <h2 class="section-label">即梦错误码</h2>
    <table class="data">
      <thead><tr><th>上游 code</th><th>网关</th><th>说明</th></tr></thead>
      <tbody>
        <tr><td class="mono">50411 / 50412 / 50413 / 50518</td><td>403 CONTENT_BLOCKED</td><td>审核失败，不重试，也不解析 data。</td></tr>
        <tr><td class="mono">50511 / 50519</td><td>403</td><td>可重试的审核或处理失败。</td></tr>
        <tr><td class="mono">50429 / 50430</td><td>429 RATE_LIMITED</td><td>限流，网关会重试提交。</td></tr>
        <tr><td class="mono">50500 / 50501</td><td>502 BAD_GATEWAY</td><td>上游内部错误。</td></tr>
      </tbody>
    </table>
        </template>

        <template v-else-if="activeCat === 'response'">
    <h2 class="section-label">返回示例</h2>
    <p class="muted tiny">成功时网关原样返回上游正文。下面是对话非流式的常见形状。用量在 <span class="mono">usage</span>，结束原因在 <span class="mono">finish_reason</span>。</p>
    <pre class="doc-code">{{ successSample }}</pre>
        </template>

        <template v-else-if="activeCat === 'stream'">
    <h2 class="section-label">流式返回</h2>
    <p class="muted tiny">响应头 <span class="mono">Content-Type: text/event-stream</span>。每行以 <span class="mono">data: </span> 开头，增量在 <span class="mono">choices[0].delta.content</span>。结束帧是 <span class="mono">data: [DONE]</span>。用量通常在结束前的最后一帧，缺失时按 0 计量。</p>
    <pre class="doc-code">{{ streamSample }}</pre>
        </template>

        <template v-else-if="activeCat === 'reject'">
    <h2 class="section-label">网关拒绝</h2>
    <p class="muted tiny">请求还没转到上游时，错误是本平台格式，并带 <span class="mono">X-Request-Id</span>。上游自己的 4xx/5xx 会原样透传。</p>
    <pre class="doc-code">{{ errorSample }}</pre>
        </template>

        <template v-else-if="activeCat === 'errors'">
    <h2 class="section-label">错误码</h2>
    <table class="data">
      <thead>
        <tr><th>HTTP</th><th>code</th><th>含义</th></tr>
      </thead>
      <tbody>
        <tr v-for="row in errors" :key="row.code">
          <td class="mono">{{ row.http }}</td>
          <td class="mono">{{ row.code }}</td>
          <td>{{ row.text }}</td>
        </tr>
      </tbody>
    </table>
    <p class="muted tiny">上游不可达返回 502 <span class="mono">BAD_GATEWAY</span>，超时返回 504 <span class="mono">GATEWAY_TIMEOUT</span>。</p>
        </template>

        <template v-else-if="activeCat === 'notes'">
    <h2 class="section-label">注意事项</h2>
    <ul class="doc-notes">
      <li>Base URL 是网关的 <span class="mono">{{ baseURL }}</span>，不是渠道页里的上游地址。</li>
      <li>不要把 Key 写进前端仓库、截图或日志。列表里之后只能看到前缀。</li>
      <li>待激活 Key 在第一次成功调用后变为生效。冻结、吊销、过期和黑名单会立即拒绝新请求。</li>
      <li>成功调用会计入用量并按已发布价格扣费或占额。余额不足是 402，配额用尽是 403，超过限流是 429。</li>
      <li>客户端超时建议不少于 60 秒。流式请求要按块读取，不要等整个 body 结束再解析。</li>
    </ul>
        </template>
      </div>
    </div>
  </section>
</template>

<script setup>
import { computed, ref } from 'vue'
import { gatewayURL } from '../api'

const tabs = [
  {
    id: 'start',
    label: '快速开始',
    cats: [
      { id: 'access', label: '接入地址' },
      { id: 'example', label: '调用示例' },
      { id: 'notes', label: '注意事项' },
    ],
  },
  {
    id: 'guide',
    label: 'API 指南',
    cats: [
      { id: 'params', label: '请求参数' },
      { id: 'media', label: '图像与视频' },
      { id: 'response', label: '返回示例' },
      { id: 'stream', label: '流式返回' },
    ],
  },
  {
    id: 'doc',
    label: 'API 文档',
    cats: [
      { id: 'reject', label: '网关拒绝' },
      { id: 'errors', label: '错误码' },
    ],
  },
]
const activeTab = ref('start')
const activeCat = ref('access')
const currentTab = computed(() => tabs.find((tab) => tab.id === activeTab.value) || tabs[0])
const currentCats = computed(() => currentTab.value.cats)

function openTab(id) {
  if (activeTab.value === id) return
  activeTab.value = id
  activeCat.value = currentTab.value.cats[0].id
}

const protocols = [
  { id: 'chat', label: '对话' },
  { id: 'completions', label: '补全' },
  { id: 'embeddings', label: '向量' },
]
const languages = [
  { id: 'curl', label: 'curl' },
  { id: 'python', label: 'Python requests' },
  { id: 'sdk', label: 'OpenAI SDK' },
  { id: 'http', label: 'HTTP Raw' },
  { id: 'node', label: 'Node.js' },
  { id: 'go', label: 'Go' },
]

const protocol = ref('chat')
const lang = ref('curl')
const stream = ref(false)
const copied = ref(false)

const baseURL = computed(() => `${gatewayURL.replace(/\/$/, '')}/v1`)
const host = computed(() => {
  try {
    return new URL(gatewayURL).host
  } catch {
    return '127.0.0.1:8080'
  }
})
const path = computed(() => {
  if (protocol.value === 'completions') return '/completions'
  if (protocol.value === 'embeddings') return '/embeddings'
  return '/chat/completions'
})
const endpoint = computed(() => `${baseURL.value}${path.value}`)
const useStream = computed(() => stream.value && protocol.value !== 'embeddings')

const payload = computed(() => {
  if (protocol.value === 'completions') {
    const body = { model: 'model-name', prompt: '简单介绍大模型', temperature: 0.7, max_tokens: 1024 }
    if (useStream.value) body.stream = true
    return body
  }
  if (protocol.value === 'embeddings') {
    return { model: 'model-name', input: '简单介绍大模型' }
  }
  const body = {
    model: 'model-name',
    messages: [
      { role: 'system', content: '你是专业助手' },
      { role: 'user', content: '简单介绍大模型' },
    ],
    temperature: 0.7,
    max_tokens: 1024,
  }
  body.stream = useStream.value
  return body
})

const snippet = computed(() => {
  const json = JSON.stringify(payload.value, null, 2)
  if (lang.value === 'curl') return curlSnippet(json)
  if (lang.value === 'python') return pythonSnippet(json)
  if (lang.value === 'sdk') return sdkSnippet()
  if (lang.value === 'http') return httpSnippet(json)
  if (lang.value === 'node') return nodeSnippet(json)
  return goSnippet(json)
})

function curlSnippet(json) {
  const lines = json.split('\n').map((line, i) => (i === 0 ? line : `    ${line}`)).join('\n')
  return `curl ${endpoint.value} \\
  -H "Content-Type: application/json" \\
  -H "Authorization: Bearer sk-xxxxxxxxxxxxxxxxxxxx" \\
  -d '${lines}'`
}

function pythonSnippet(json) {
  const body = json.replace(/: true/g, ': True').replace(/: false/g, ': False')
  if (!useStream.value) {
    return `import requests

url = "${endpoint.value}"
api_key = "sk-xxxxxxxxxxxxxxxxxxxx"

headers = {
    "Content-Type": "application/json",
    "Authorization": f"Bearer {api_key}",
}

payload = ${body}

resp = requests.post(url, headers=headers, json=payload, timeout=60)
print(resp.status_code)
print(resp.json())`
  }
  return `import requests

url = "${endpoint.value}"
api_key = "sk-xxxxxxxxxxxxxxxxxxxx"
headers = {
    "Content-Type": "application/json",
    "Authorization": f"Bearer {api_key}",
}
payload = ${body}

with requests.post(url, headers=headers, json=payload, stream=True, timeout=60) as resp:
    for line in resp.iter_lines():
        if not line:
            continue
        text = line.decode("utf-8")
        if text.startswith("data: "):
            print(text[6:])`
}

function sdkSnippet() {
  const call = protocol.value === 'embeddings'
    ? `resp = client.embeddings.create(
    model="model-name",
    input="简单介绍大模型",
)
print(resp.data[0].embedding[:8])`
    : protocol.value === 'completions'
      ? `resp = client.completions.create(
    model="model-name",
    prompt="简单介绍大模型",
    temperature=0.7,
    max_tokens=1024,
)
print(resp.choices[0].text)`
      : `resp = client.chat.completions.create(
    model="model-name",
    messages=[
        {"role": "system", "content": "你是专业助手"},
        {"role": "user", "content": "简单介绍大模型"},
    ],
    temperature=0.7,
    max_tokens=1024,
)
print(resp.choices[0].message.content)`
  if (!useStream.value) {
    return `from openai import OpenAI

client = OpenAI(
    api_key="sk-xxxxxxxxxxxxxxxxxxxx",
    base_url="${baseURL.value}",
)

${call}`
  }
  const streamCall = protocol.value === 'completions'
    ? `stream = client.completions.create(
    model="model-name",
    prompt="简单介绍大模型",
    temperature=0.7,
    stream=True,
)
for chunk in stream:
    if chunk.choices and chunk.choices[0].text:
        print(chunk.choices[0].text, end="")`
    : `stream = client.chat.completions.create(
    model="model-name",
    messages=[{"role": "user", "content": "简单介绍大模型"}],
    temperature=0.7,
    stream=True,
)
for chunk in stream:
    if chunk.choices and chunk.choices[0].delta.content:
        print(chunk.choices[0].delta.content, end="")`
  return `from openai import OpenAI

client = OpenAI(
    api_key="sk-xxxxxxxxxxxxxxxxxxxx",
    base_url="${baseURL.value}",
)

${streamCall}`
}

function httpSnippet(json) {
  return `POST ${path.value} HTTP/1.1
Host: ${host.value}
Content-Type: application/json
Authorization: Bearer sk-xxxxxxxxxxxxxxxxxxxx

${json}`
}

function nodeSnippet(json) {
  if (!useStream.value) {
    return `const url = "${endpoint.value}";
const apiKey = "sk-xxxxxxxxxxxxxxxxxxxx";

const res = await fetch(url, {
  method: "POST",
  headers: {
    "Content-Type": "application/json",
    Authorization: \`Bearer \${apiKey}\`,
  },
  body: JSON.stringify(${json}),
});
const data = await res.json();
console.log(res.status, data);`
  }
  return `const url = "${endpoint.value}";
const apiKey = "sk-xxxxxxxxxxxxxxxxxxxx";

const res = await fetch(url, {
  method: "POST",
  headers: {
    "Content-Type": "application/json",
    Authorization: \`Bearer \${apiKey}\`,
  },
  body: JSON.stringify(${json}),
});
const reader = res.body.getReader();
const decoder = new TextDecoder();
while (true) {
  const { value, done } = await reader.read();
  if (done) break;
  process.stdout.write(decoder.decode(value));
}`
}

function goSnippet(json) {
  return `package main

import (
	"bytes"
	"fmt"
	"io"
	"net/http"
	"time"
)

func main() {
	payload := []byte(\`${json}\`)
	req, err := http.NewRequest(http.MethodPost, "${endpoint.value}", bytes.NewReader(payload))
	if err != nil {
		panic(err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer sk-xxxxxxxxxxxxxxxxxxxx")

	client := &http.Client{Timeout: 60 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		panic(err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	fmt.Println(resp.Status)
	fmt.Println(string(body))
}`
}

const successSample = `{
  "id": "chatcmpl-example",
  "object": "chat.completion",
  "choices": [
    {
      "index": 0,
      "message": { "role": "assistant", "content": "大模型是…" },
      "finish_reason": "stop"
    }
  ],
  "usage": { "prompt_tokens": 18, "completion_tokens": 42, "total_tokens": 60 }
}`

const streamSample = `data: {"choices":[{"index":0,"delta":{"role":"assistant"}}]}

data: {"choices":[{"index":0,"delta":{"content":"大模型"}}]}

data: {"choices":[{"index":0,"delta":{},"finish_reason":"stop"}],"usage":{"prompt_tokens":12,"completion_tokens":8,"total_tokens":20}}

data: [DONE]`

const errorSample = `{
  "error": {
    "code": "TOKEN_INVALID",
    "message": "missing or invalid api key",
    "request_id": "req_example"
  }
}`

const errors = [
  { http: 401, code: 'TOKEN_INVALID', text: '缺少 Key，或 Key 无法识别。' },
  { http: 401, code: 'TOKEN_EXPIRED', text: 'Key 已过期。' },
  { http: 401, code: 'TOKEN_REVOKED', text: 'Key 已吊销。' },
  { http: 401, code: 'TOKEN_FROZEN', text: 'Key 已冻结。' },
  { http: 401, code: 'TENANT_INACTIVE', text: '租户停用或处于欠费停用。' },
  { http: 400, code: 'INVALID_REQUEST', text: 'JSON 不合法，或缺少 model / messages / prompt / input。' },
  { http: 422, code: 'VALIDATION_ERROR', text: '字段类型不符，或在向量接口上传了 stream。' },
  { http: 403, code: 'MODEL_NOT_AUTHORIZED', text: '当前 Key 未被授权调用该模型。' },
  { http: 403, code: 'MODEL_OFFLINE', text: '模型已下线。' },
  { http: 404, code: 'MODEL_NOT_FOUND', text: '模型名没有可用路由。' },
  { http: 403, code: 'QUOTA_EXCEEDED', text: '本账期配额已用尽。' },
  { http: 429, code: 'RATE_LIMITED', text: '超过限流。' },
  { http: 402, code: 'INSUFFICIENT_BALANCE', text: '账户余额不足。' },
  { http: 403, code: 'IP_NOT_ALLOWED', text: '来源 IP 不在该 Key 的允许列表。' },
  { http: 403, code: 'BLACKLISTED', text: 'Key、前缀或客户端 IP 在平台黑名单。' },
  { http: 403, code: 'CONTENT_BLOCKED', text: '输入或输出被安全策略拦截。' },
  { http: 503, code: 'SERVICE_UNAVAILABLE', text: '没有健康的上游渠道。' },
  { http: 501, code: 'VIDEO_ADAPTER_UNAVAILABLE', text: '该渠道还没有视频生成适配器。' },
  { http: 501, code: 'SPEECH_ADAPTER_UNAVAILABLE', text: '语音合成还没有厂商适配，本次不会转发到对话接口。' },
  { http: 503, code: 'PRICE_UNAVAILABLE', text: '没有已发布价格。图像需要按张定价。' },
]

async function copySnippet() {
  try {
    await navigator.clipboard.writeText(snippet.value)
    copied.value = true
  } catch {
    copied.value = false
  }
  window.setTimeout(() => { copied.value = false }, 1500)
}
</script>

<style scoped>
.guide-shell { padding-top: 0.85rem; }
.guide-tabs {
  display: flex;
  gap: 1.75rem;
  border-bottom: 1px solid var(--line);
}
.guide-tabs button {
  appearance: none;
  background: none;
  border: 0;
  border-bottom: 2px solid transparent;
  margin-bottom: -1px;
  padding: 0.55rem 0 0.7rem;
  font: inherit;
  font-size: 0.95rem;
  font-weight: 650;
  color: var(--text);
  cursor: pointer;
}
.guide-tabs button.on {
  color: #1677ff;
  border-bottom-color: #1677ff;
}
.guide-split {
  display: grid;
  grid-template-columns: 11.5rem minmax(0, 1fr);
  gap: 1.35rem;
  align-items: start;
  margin-top: 0.85rem;
}
.guide-nav {
  display: flex;
  flex-direction: column;
  gap: 0.15rem;
}
.guide-nav button {
  appearance: none;
  text-align: left;
  border: 0;
  background: transparent;
  border-radius: 0.4rem;
  padding: 0.55rem 0.75rem;
  font: inherit;
  font-size: 0.9rem;
  color: var(--text);
  cursor: pointer;
}
.guide-nav button.on {
  color: #1677ff;
  background: #e8f3ff;
}
.guide-pane { min-width: 0; }
.guide-pane > .section-label:first-child { margin-top: 0.15rem; }
@media (max-width: 720px) {
  .guide-split { grid-template-columns: 1fr; }
}
</style>
