主流云平台模型 API 调用示例总结
参考：阿里云百炼、腾讯云混元、火山引擎方舟、百度千帆、OpenAI 官方文档风格
通用特点：统一使用 HTTP POST + JSON，支持 curl、Python SDK、HTTP Raw，部分支持 JS/Go；分为非流式（一次性返回）和流式 SSE（逐字输出）两类。
公共约定：
请求头：Authorization: Bearer {API_KEY}
内容类型：Content-Type: application/json
接口地址：/v1/chat/completions（绝大多数大模型网关兼容 OpenAI 协议）
一、curl 示例（最通用，所有云平台文档必放）
非流式调用
bash
curl https://xxx.xxx.com/v1/chat/completions \
  -H "Content-Type: application/json" \
  -H "Authorization: Bearer sk-xxxxxxxxxxxxxxxxxxxx" \
  -d '{
    "model": "model-name",
    "messages": [
      {"role": "system", "content": "你是专业助手"},
      {"role": "user", "content": "简单介绍大模型"}
    ],
    "temperature": 0.7,
    "max_tokens": 1024,
    "stream": false
  }'
流式调用（SSE）
bash
curl https://xxx.xxx.com/v1/chat/completions \
  -H "Content-Type: application/json" \
  -H "Authorization: Bearer sk-xxxxxxxxxxxxxxxxxxxx" \
  -d '{
    "model": "model-name",
    "messages": [{"role": "user", "content": "简单介绍大模型"}],
    "temperature": 0.7,
    "stream": true
  }'
二、Python 示例（两种写法：原生 requests、OpenAI 兼容 SDK）
1. requests 原生 HTTP 调用
python
import requests

url = "https://xxx.xxx.com/v1/chat/completions"
api_key = "sk-xxxxxxxxxxxxxxxxxxxx"

headers = {
    "Content-Type": "application/json",
    "Authorization": f"Bearer {api_key}"
}

payload = {
    "model": "model-name",
    "messages": [{"role": "user", "content": "简单介绍大模型"}],
    "temperature": 0.7,
    "stream": False
}

resp = requests.post(url, headers=headers, json=payload)
print(resp.json())
2. OpenAI 兼容 SDK（很多云平台直接兼容此方式）
python
from openai import OpenAI

client = OpenAI(
    api_key="sk-xxxxxxxxxxxxxxxxxxxx",
    base_url="https://xxx.xxx.com/v1"
)

resp = client.chat.completions.create(
    model="model-name",
    messages=[{"role": "user", "content": "简单介绍大模型"}],
    temperature=0.7
)
print(resp.choices[0].message.content)
流式 SDK 示例：
python
stream = client.chat.completions.create(
    model="model-name",
    messages=[{"role": "user", "content": "简单介绍大模型"}],
    stream=True
)
for chunk in stream:
    if chunk.choices and chunk.choices[0].delta.content:
        print(chunk.choices[0].delta.content, end="")
三、HTTP Raw 请求示例（适合 Postman、ApiPost 调试）
http
POST /v1/chat/completions HTTP/1.1
Host: xxx.xxx.com
Content-Type: application/json
Authorization: Bearer sk-xxxxxxxxxxxxxxxxxxxx

{
    "model": "model-name",
    "messages": [{"role": "user", "content": "简单介绍大模型"}],
    "temperature": 0.7,
    "max_tokens": 1024,
    "stream": false
}
四、JavaScript（Node.js）示例
javascript
const fetch = require('node-fetch');

const url = "https://xxx.xxx.com/v1/chat/completions";
const apiKey = "sk-xxxxxxxxxxxxxxxxxxxx";

async function chat() {
  const res = await fetch(url, {
    method: "POST",
    headers: {
      "Content-Type": "application/json",
      "Authorization": `Bearer ${apiKey}`
    },
    body: JSON.stringify({
      model: "model-name",
      messages: [{ role: "user", content: "简单介绍大模型" }],
      temperature: 0.7
    })
  });
  const data = await res.json();
  console.log(data.choices[0].message.content);
}
chat();
五、Go 示例（部分云平台文档提供）
go
package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
)

func main() {
	url := "https://xxx.xxx.com/v1/chat/completions"
	apiKey := "sk-xxxxxxxxxxxxxxxxxxxx"

	payload := map[string]interface{}{
		"model": "model-name",
		"messages": []map[string]string{
			{"role": "user", "content": "简单介绍大模型"},
		},
		"temperature": 0.7,
	}
	jsonData, _ := json.Marshal(payload)

	req, _ := http.NewRequest("POST", url, bytes.NewBuffer(jsonData))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+apiKey)

	client := &http.Client{}
	resp, _ := client.Do(req)
	defer resp.Body.Close()
	fmt.Println(resp.Status)
}
主流云平台文档通用结构总结（可直接套用进你的文档）
接口概述：接口地址、协议、鉴权方式、支持能力（对话 / 流式 / 函数调用）
请求参数说明：model、messages、temperature、max_tokens、stream、top_p 等
响应参数说明：choices、usage（token 消耗）、finish_reason
调用示例（按优先级排序）
curl
Python（requests + SDK 两种）
HTTP Raw
Node.js
Go / Java（可选）
流式返回说明：SSE 协议、chunk 结构、结束标识
错误码：401 鉴权失败、429 限流、400 参数错误、500 服务异常
注意事项：API 密钥安全、token 计费、并发限制、超时设置
✅ 云平台文档示例编排小技巧：
优先放 curl，运维 / 测试人员最常用；
然后 Python，开发者使用最多；
同一语言分非流式和流式两个 tab；
示例中的密钥、域名统一用占位符，提醒用户替换；
每个示例后面附带返回结果样例。