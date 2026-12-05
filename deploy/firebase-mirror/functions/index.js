// Cloudrix subscription mirror for Firebase Hosting.
//
// Client apps fetch https://<project>.firebaseapp.com/sub/<token>; Hosting
// hands the request to this function, which fetches the same path from the
// panel with the app's headers (x-hwid, x-device-model, …) and returns the
// panel's answer. The panel sees the device ID as if the app came directly,
// and the secret lets it trust the user's real IP sent along.
const { onRequest } = require("firebase-functions/v2/https");

const PANEL_URL = (process.env.PANEL_URL || "").replace(/\/+$/, "");
const SECRET = process.env.MIRROR_SECRET || "";
const SUB_PATH = (process.env.SUB_PATH || "/sub").replace(/\/+$/, "");

// Only the subscription and the files its web page needs pass; the panel's
// admin UI and API stay unreachable through the mirror.
function allowed(path) {
  return path.startsWith(SUB_PATH + "/") || path.startsWith("/assets/") || /^\/[\w.-]+\.(svg|png|ico|webmanifest)$/.test(path);
}

// Request headers not to pass on: connection-level ones and those Google
// adds on the way in.
const DROP_IN = /^(host|connection|content-length|transfer-encoding|keep-alive|upgrade|forwarded|x-forwarded-.*|x-cloud-trace-context|traceparent|function-execution-id|x-appengine-.*|x-firebase-.*|fastly-.*|cdn-loop|via|x-cloudrix-.*|cookie)$/i;
// Response headers the runtime sets itself.
const DROP_OUT = /^(connection|content-length|content-encoding|transfer-encoding|keep-alive)$/i;

exports.mirror = onRequest({ region: "europe-west1", memory: "256MiB", timeoutSeconds: 30, maxInstances: 10 }, async (req, res) => {
  if (!PANEL_URL || !SECRET) {
    res.status(500).send("mirror is not configured: set PANEL_URL and MIRROR_SECRET");
    return;
  }
  if (!["GET", "HEAD"].includes(req.method) || !allowed(req.path)) {
    res.status(404).send("Not found");
    return;
  }
  const headers = {};
  for (const [k, v] of Object.entries(req.headers)) {
    if (!DROP_IN.test(k) && typeof v === "string") headers[k] = v;
  }
  // The first X-Forwarded-For entry is the app's IP as Firebase saw it.
  const clientIP = String(req.headers["x-forwarded-for"] || req.ip || "").split(",")[0].trim();
  headers["x-cloudrix-mirror"] = SECRET;
  if (clientIP) headers["x-cloudrix-client-ip"] = clientIP;
  headers["x-forwarded-proto"] = "https";

  try {
    const r = await fetch(PANEL_URL + req.originalUrl, { method: req.method, headers, redirect: "manual" });
    r.headers.forEach((v, k) => {
      if (!DROP_OUT.test(k)) res.set(k, v);
    });
    res.set("Cache-Control", "no-store"); // never cache one user's keys at the CDN
    res.status(r.status).send(Buffer.from(await r.arrayBuffer()));
  } catch (e) {
    console.error("panel fetch failed", e);
    res.status(502).send("panel is unreachable");
  }
});
