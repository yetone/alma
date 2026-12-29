// This document gets only local assets. The response is data for Renderer.
const policy = document.createElement("meta");
policy.httpEquiv = "Content-Security-Policy";
policy.content = "default-src 'none'; img-src data:; font-src data:; style-src 'unsafe-inline'; base-uri 'none'; form-action 'none'";
document.head.append(policy);
const style = document.createElement("style");
style.textContent = css + "\n#openui { padding: 2px; } .openui-card { max-width: 100%; }";
document.head.append(style);
const html = document.documentElement;
function theme() {
  html.dataset.openuiTheme = html.classList.contains("dark") ? "dark" : "light";
}
theme();
new MutationObserver(theme).observe(html, { attributes: true, attributeFilter: ["class"] });

const { React, createRoot, Renderer, openuiChatLibrary: library } = window.__OpenUI;
const container = document.getElementById("openui");
const fallback = document.getElementById("openui-source");
const root = createRoot(container);
function onAction(event) {
  // Leave form fields in the card. Only the requested message goes to the draft.
  if (event.type === "continue_conversation" && event.humanFriendlyMessage) {
    window.sendPrompt(event.humanFriendlyMessage);
  }
}
window.renderOpenUI = (response, isStreaming) => {
  fallback.hidden = true;
  fallback.textContent = response;
  container.inert = isStreaming;
  root.render(React.createElement(Renderer, {
    library, response, isStreaming, onAction,
    onError(errors) {
      fallback.hidden = isStreaming || !errors.some(e => e.severity !== "warning");
    }
  }));
};
