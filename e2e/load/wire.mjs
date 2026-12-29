import http from "node:http";
import { createRequire } from "node:module";

const { ws: WebSocket } = createRequire(import.meta.url)("playwright-core/lib/utilsBundle");

async function response(res) {
  const chunks = [];
  for await (const chunk of res) chunks.push(chunk);
  const bytes = Buffer.concat(chunks);
  const type = res.headers["content-type"] ?? "";
  let body = bytes.toString();
  if (type.includes("json") && bytes.length) {
    try {
      body = JSON.parse(body);
    } catch {
      body = { invalidJSON: body };
    }
  } else if (!Buffer.from(body).equals(bytes)) {
    body = { base64: bytes.toString("base64") };
  }
  return { status: res.statusCode, headers: res.headersDistinct, body };
}

export function request(base, method, path, data, headers = {}) {
  const content = data === undefined || Buffer.isBuffer(data) ? data : Buffer.from(JSON.stringify(data));
  return new Promise((resolve, reject) => {
    const req = http.request(base, {
      method, path,
      headers: {
        ...(content && { "content-type": "application/json", "content-length": content.length }),
        ...headers,
      },
      signal: AbortSignal.timeout(15000),
    }, res => resolve(response(res)));
    req.on("error", reject);
    req.end(content);
  });
}

export function socket(base, path, headers, commands, until, observe = () => {}) {
  return new Promise((resolve, reject) => {
    const { "x-calin-browser-key": key, ...other } = headers;
    const protocols = key ? ["calin", "calin-browser-key." + key] : [];
    const peer = new WebSocket(base.replace(/^http/, "ws") + path, protocols, {
      headers: other, perMessageDeflate: false, handshakeTimeout: 10000,
    });
    const timer = setTimeout(() => {
      reject(new Error("Timed out waiting for " + until + " on " + path));
      peer.terminate();
    }, 15000);
    const messages = [];
    let upgrade;
    peer.on("upgrade", res => {
      upgrade = { status: res.statusCode, headers: res.headersDistinct, messages };
    });
    peer.on("unexpected-response", (_, res) => {
      clearTimeout(timer);
      resolve(response(res));
    });
    peer.on("error", reject);
    peer.on("close", () => {
      clearTimeout(timer);
      if (upgrade) resolve(upgrade);
    });
    peer.on("open", () => {
      for (const command of commands) peer.send(command);
    });
    peer.on("message", (data, binary) => {
      let msg;
      try {
        msg = binary ? { base64: data.toString("base64") } : JSON.parse(data);
      } catch {
        msg = { invalidJSON: data.toString() };
      }
      messages.push(msg);
      try {
        observe(msg, peer);
        if (typeof until === "function" ? until(msg) : msg.op === until) peer.close();
      } catch (error) {
        reject(error);
        peer.terminate();
      }
    });
  });
}
