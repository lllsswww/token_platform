"""Call glm-4.7-flash through the platform gateway (OpenAI-compatible).

Matches the portal Call Guide:
  POST {GATEWAY}/v1/chat/completions
  Authorization: Bearer sk-...

Usage:
  python test_glm47_flash.py
  python test_glm47_flash.py --stream
  python test_glm47_flash.py --prompt "hello"
"""

from __future__ import annotations

import argparse
import json
import sys

try:
    import requests
except ImportError:
    print("请先安装: pip install requests", file=sys.stderr)
    sys.exit(1)

DEFAULT_GATEWAY = "http://127.0.0.1:8080"
DEFAULT_MODEL = "glm-4.7-flash"
DEFAULT_API_KEY = "sk-19f475c18182ea5908026c913a294c0250c074301a184398"


def build_payload(model: str, prompt: str, stream: bool) -> dict:
    payload = {
        "model": model,
        "messages": [
            {"role": "user", "content": prompt},
        ],
        "temperature": 1.0,
        "thinking": {"type": "enabled"},
    }
    if stream:
        payload["stream"] = True
    return payload


def call_once(url: str, api_key: str, payload: dict, timeout: int) -> None:
    headers = {
        "Content-Type": "application/json",
        "Authorization": f"Bearer {api_key}",
    }
    resp = requests.post(url, headers=headers, json=payload, timeout=timeout)
    print("status:", resp.status_code)
    try:
        data = resp.json()
    except Exception:
        print(resp.text)
        resp.raise_for_status()
        return
    print(json.dumps(data, ensure_ascii=False, indent=2))
    if not resp.ok:
        sys.exit(1)
    choice = (data.get("choices") or [{}])[0]
    msg = choice.get("message") or {}
    content = msg.get("content")
    if content:
        print("\n--- assistant ---\n" + content)


def call_stream(url: str, api_key: str, payload: dict, timeout: int) -> None:
    headers = {
        "Content-Type": "application/json",
        "Authorization": f"Bearer {api_key}",
    }
    with requests.post(url, headers=headers, json=payload, stream=True, timeout=timeout) as resp:
        print("status:", resp.status_code)
        if not resp.ok:
            print(resp.text)
            sys.exit(1)
        for line in resp.iter_lines():
            if not line:
                continue
            text = line.decode("utf-8")
            if text.startswith("data: "):
                chunk = text[6:]
                if chunk.strip() == "[DONE]":
                    print("\n[DONE]")
                    break
                print(chunk)


def main() -> None:
    p = argparse.ArgumentParser(description="Test glm-4.7-flash via token platform gateway")
    p.add_argument("--gateway", default=DEFAULT_GATEWAY, help="Gateway base URL")
    p.add_argument("--key", default=DEFAULT_API_KEY, help="Platform API Key")
    p.add_argument("--model", default=DEFAULT_MODEL)
    p.add_argument("--prompt", default="Introduce yourself in one short sentence.")
    p.add_argument("--stream", action="store_true")
    p.add_argument("--timeout", type=int, default=120)
    args = p.parse_args()

    if not args.key:
        print("缺少 API Key：请在脚本 DEFAULT_API_KEY 中填写", file=sys.stderr)
        sys.exit(2)

    url = args.gateway.rstrip("/") + "/v1/chat/completions"
    payload = build_payload(args.model, args.prompt, args.stream)
    print("POST", url)
    print("model:", args.model)

    if args.stream:
        call_stream(url, args.key, payload, args.timeout)
    else:
        call_once(url, args.key, payload, args.timeout)


if __name__ == "__main__":
    main()
