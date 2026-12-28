import { isDeepStrictEqual } from "node:util";

function display(value) {
  return value === undefined ? "<absent>" : JSON.stringify(value);
}

function comparable(a, b) {
  return a && b && typeof a === "object" && typeof b === "object" && Array.isArray(a) === Array.isArray(b);
}

export function differences(left, right) {
  const result = [];
  function visit(path, a, b) {
    if (isDeepStrictEqual(a, b)) return;
    if (comparable(a, b)) {
      for (const key of new Set([...Object.keys(a), ...Object.keys(b)])) visit(path + "." + key, a[key], b[key]);
    } else result.push(path + "  " + display(a) + " != " + display(b));
  }
  const count = Math.max(left.length, right.length);
  for (let i = 0; i < count; i++) visit((i + 1) + " " + (left[i] ?? right[i]).request, left[i], right[i]);
  return result;
}

const timeField = /(_at|_since|_ts|^at|^ts|^next|^from|^to|^start|^end|^modified|^last_activity)$/;

const measured = new Set(["server_bytes", "children_bytes", "machine_used_bytes", "cpu_percent"]);

class Names {
  ids = new Map();
  opaque = new Map();
  suffixes = new Map();
  commits = new Map();

  constructor({ root, port, issuer }) {
    this.root = root;
    this.port = port;
    this.issuer = issuer;
  }

  name = id => {
    if (!this.ids.has(id)) this.ids.set(id, "<id" + this.ids.size + ">");
    return this.ids.get(id);
  };

  ulid = id => {
    const alias = this.name(id.toUpperCase());
    this.suffixes.set(id.slice(-6).toLowerCase(), alias);
    return alias;
  };

  string(value) {
    if (this.issuer) value = value.replaceAll(this.issuer, "<issuer>");
    return value.replaceAll(this.root, "<root>")
      .replaceAll(":" + this.port, ":<port>").replaceAll("%3A" + this.port, "%3A<port>")
      .replace(/\b[a-f0-9]{40}\b/g, sha => this.commits.get(sha) ?? sha)
      .replace(/(?<![0-9a-f])[01][0-9A-HJKMNP-TV-Z]{25}(?![0-9a-f])/gi, this.ulid)
      .replace(/(calin\/[\w-]+-)([0-9a-hjkmnp-tv-z]{6})\b/g, (_, prefix, tail) => prefix + (this.suffixes.get(tail) ?? tail))
      .replace(/[A-Za-z0-9_-]{22}/g, id => this.opaque.get(id) ?? id);
  }

  number(value, key) {
    if (!Number.isSafeInteger(value)) return value;
    if (key === "spent_ms" && value >= 0) {
      this.lengthDelta += String(value).length - 1;
      return "<duration>";
    }
    if (value >= 1e12 && value < 1e13 && timeField.test(key)) return "<time>";
    if (measured.has(key) && value >= 0) {
      this.lengthDelta += String(value).length - 1;
      return "<measured>";
    }
    return value;
  }

  header(value, key) {
    if (key === "date" && new Date(value).toUTCString() === value) return "<date>";
    if (key === "sec-websocket-accept") return "<handshake>";
    if (key === "set-cookie") return value.replace(/^([^=]+=)([^;]+)/, (_, prefix, token) => prefix + this.name(token));
    if (key === "location") value = value.replace(/([?&](?:state|nonce|code_challenge)=)([^&]+)/g, (_, prefix, id) => prefix + this.name(id));
    return this.string(value);
  }

  clean(value, key) {
    if (Array.isArray(value)) return value.map(v => this.clean(v, key));
    if (value && typeof value === "object")
      return Object.fromEntries(Object.keys(value).sort().map(k => [this.string(k), this.clean(value[k], k)]));
    if (typeof value !== "string") return this.number(value, key);
    if (key === "text") value = value.replace(/resets in (?:\d+ h )?\d+ min/g, duration => {
      this.lengthDelta += duration.length - "resets in 0 min".length;
      return "resets in <duration>";
    });
    if (key === "id" && /^[\w-]{22}$/.test(value)) this.opaque.set(value, this.name(value));
    if (["key", "token", "public_key"].includes(key) && value.length >= 20) return this.name(value);
    if (key === "code" && value.length >= 6) return this.name(value);
    return this.string(value);
  }

  reply({ headers, ...reply }) {
    this.lengthDelta = 0;
    const result = this.clean(reply);
    if (!headers) return result;
    result.headers = Object.fromEntries(Object.entries(headers).map(([key, values]) =>
      [key, values.map(value => this.header(value, key))]));
    // https://www.rfc-editor.org/rfc/rfc9110#section-7.6.1: connection options are case-insensitive.
    result.headers.connection &&= result.headers.connection.map(value => value.toLowerCase());
    const length = result.headers["content-length"];
    if (length && this.lengthDelta) length[0] = String(Number(length[0]) - this.lengthDelta);
    return result;
  }
}

export function transcript(server) {
  const names = new Names(server);
  const entries = [];
  entries.commit = (sha, repo) => names.commits.set(sha, "<commit:" + repo + ">");
  entries.add = (request, reply) => entries.push({ request: names.string(request), ...names.reply(reply) });
  return entries;
}
