"""Use with python -i. Send only explicit requests to the local practice ports."""
from collections import namedtuple
import http.client
import json

Reply = namedtuple("Reply", "status headers body")


def request(path, body=None, *, port=8180, headers=None, method=None):
    """One HTTP exchange. No proxy, redirect, retries, authentication or provider SDK."""
    if port not in (8180, 8181, 8182, 8183, 8184, 8185) or not path.startswith("/"):
        raise ValueError("Use a practice port and a path beginning with /")
    conn = http.client.HTTPConnection("127.0.0.1", port, timeout=10)
    payload = json.dumps(body).encode() if body is not None else None
    verb = method or ("GET" if body is None else "POST")
    try:
        conn.request(verb, path, payload, {"Content-Type": "application/json", **(headers or {})})
        response = conn.getresponse()
        raw = response.read().decode()
        try:
            data = json.loads(raw)
        except json.JSONDecodeError:
            data = raw
        print(verb, path, "->", response.status)
        return Reply(response.status, response.headers, data)
    finally:
        conn.close()


def chat(prompt, *, model="parcel", session=None, **options):
    messages = [{"role": "user", "content": prompt}]
    headers = {"X-Session-Id": session} if session else {}
    return request("/v1/chat/completions", {"model": model, "messages": messages, **options},
                   headers=headers)


def answer(reply):
    if reply.status != 200:
        raise ValueError(f"Expected HTTP 200, got {reply.status}. Inspect the reply body.")
    return reply.body["choices"][0]["message"]["content"]


if __name__ == "__main__":
    print("Ready. Try request('/api/v1/ready').status or answer(chat('track PK-42')).")
