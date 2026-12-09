// Real transport: same-origin REST + /ws with auto-reconnect (backoff ≤ 1 s:
// after a hub failover the UI is back ≤ 1 s after the new hub binds).
export function createTransport({ onMessage, onStatus }) {
  let ws, backoff = 250, closed = false;
  function connect() {
    onStatus('connecting');
    ws = new WebSocket(`${location.protocol === 'https:' ? 'wss' : 'ws'}://${location.host}/ws`);
    ws.onopen = () => { backoff = 250; onStatus('connected'); };
    ws.onmessage = (e) => { try { onMessage(JSON.parse(e.data)); } catch (err) { console.warn('bad ws msg', err); } };
    ws.onclose = () => {
      if (closed) return;
      onStatus('lost');
      setTimeout(connect, backoff);
      backoff = Math.min(backoff * 2, 1000);
    };
    ws.onerror = () => ws.close();
  }
  connect();
  async function request(method, path, body) {
    try {
      const res = await fetch(path, {
        method, headers: body ? { 'Content-Type': 'application/json' } : undefined,
        body: body ? JSON.stringify(body) : undefined,
      });
      const txt = await res.text();
      let data; try { data = JSON.parse(txt); } catch { data = { ok: res.ok, reason: txt || res.statusText }; }
      if (!res.ok && data.ok === undefined) data = { ok: false, reason: `${res.status} ${txt}` };
      return data;
    } catch (err) {
      return { ok: false, reason: String(err) };
    }
  }
  return {
    post: (path, body) => request('POST', path, body ?? {}),
    get: (path) => request('GET', path),
    close() { closed = true; ws?.close(); },
  };
}
