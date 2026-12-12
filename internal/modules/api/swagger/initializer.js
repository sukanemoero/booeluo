(() => {
  "use strict";
  const enabled = window.booeluoDocsTryItOut === true;
  const status = document.getElementById("docs-status");
  const origin = window.location.origin;
  async function start() {
    let csrf = "";
    if (enabled) {
      const response = await fetch("/v1/session", {credentials: "same-origin", cache: "no-store"});
      if (!response.ok) throw new Error("Session is unavailable; sign in again.");
      const session = await response.json();
      if (session.role !== "admin" || session.auth !== "session" || !session.csrf_token) {
        throw new Error("An administrator browser session is required.");
      }
      csrf = session.csrf_token;
    }
    status.textContent = enabled ? "Interactive requests enabled." : "Read-only documentation.";
    window.SwaggerUIBundle({
      url: "/openapi.yaml",
      dom_id: "#swagger-ui",
      presets: [window.SwaggerUIBundle.presets.apis],
      queryConfigEnabled: false,
      persistAuthorization: false,
      validatorUrl: null,
      tryItOutEnabled: false,
      supportedSubmitMethods: enabled ? ["get", "post", "patch", "delete", "put", "head", "options"] : [],
      showMutatedRequest: false,
      requestInterceptor: (request) => {
        const target = new URL(request.url, origin);
        if (target.origin !== origin || target.username || target.password ||
            !(target.pathname === "/openapi.yaml" || target.pathname.startsWith("/v1/") ||
              target.pathname.startsWith("/health/") || target.pathname === "/metrics")) {
          throw new Error("External or unexpected request target rejected");
        }
        request.credentials = "same-origin";
        const method = (request.method || "GET").toUpperCase();
        if (!["GET", "HEAD", "OPTIONS"].includes(method)) {
          if (!enabled) throw new Error("Interactive requests are disabled");
          request.headers = request.headers || {};
          if (!Object.keys(request.headers).some(key => key.toLowerCase() === "authorization")) {
            request.headers["X-CSRF-Token"] = csrf;
          }
        }
        return request;
      }
    });
  }
  start().catch(() => { status.textContent = "Documentation could not start. Sign in as an administrator and reload."; });
})();
