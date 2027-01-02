package app

import "strings"

// bpgWebCSP is injected into a Web widget document before its styles and
// content: an opaque-origin sandbox has no same-origin access, and the
// policy lets only inline code and the CDNs generated widgets may use
// (generativeUIGuidelines.ts) load; the server's origin and storage stay out.
const bpgWebCSP = `<meta http-equiv="Content-Security-Policy" content="default-src 'none'; script-src 'unsafe-inline' https://cdnjs.cloudflare.com https://cdn.jsdelivr.net https://unpkg.com https://esm.sh; style-src 'unsafe-inline' https://cdnjs.cloudflare.com https://cdn.jsdelivr.net https://unpkg.com; img-src data: blob: https://cdnjs.cloudflare.com https://cdn.jsdelivr.net https://unpkg.com; media-src data: blob:; font-src data:; connect-src https://cdnjs.cloudflare.com https://cdn.jsdelivr.net https://unpkg.com https://esm.sh; base-uri 'none'; form-action 'none'">`

// bpgWebBootScript runs in a Web widget document before its content: it
// applies the parent's in-place theme updates, answers the parent's token
// check, reports navigation with its secret token, and tells the parent the
// document is ready for its current theme.
const bpgWebBootScript = `(function(){
var selfScript = document.currentScript;
var parentWin = window.parent;
var tok = "__ALMA_TOKEN__";
if (selfScript && selfScript.parentNode) selfScript.parentNode.removeChild(selfScript);
window.addEventListener('message', function(e){
  var d = e.data;
  if (!d || typeof d !== 'object' || e.source !== parentWin) return;
  if (d.type === 'alma-check') {
    parentWin.postMessage({type:'alma-checked', token:tok}, '*');
    return;
  }
  if (d.type !== 'alma-theme') return;
  var r = document.documentElement;
  r.setAttribute('data-theme', d.dark ? 'dark' : 'light');
  r.classList.toggle('dark', !!d.dark);
  var s = document.getElementById('alma-theme');
  if (s) s.textContent = typeof d.css === 'string' ? d.css : '';
});
window.addEventListener('pagehide', function(){
  parentWin.postMessage({type:'alma-leave', token:tok}, '*');
});
document.addEventListener('DOMContentLoaded', function(){
  parentWin.postMessage({type:'alma-ready', token:tok}, '*');
});
})();`

// bpgWebDoc gives a full widget document its CSP and boot script, before its
// styles so the policy covers everything the document loads and the script
// is listening before the widget's own scripts run.
func bpgWebDoc(doc, token string) string {
	boot := bpgWebCSP + "<script>" + strings.Replace(bpgWebBootScript, "__ALMA_TOKEN__", token, 1) + "</script>\n"
	if i := strings.Index(doc, "<style>"); i >= 0 {
		return doc[:i] + boot + doc[i:]
	}
	if i := strings.Index(doc, "</head>"); i >= 0 {
		return doc[:i] + boot + doc[i:]
	}
	return boot + doc
}

// bpgMainFrameApp reports whether a is the top-level Web app. Child Apps
// (dock side chats, Quick Chat, extra windows) keep the native placeholder
// fallback instead of owning sandboxed frames in the shared page.
func (a *App) bpgMainFrameApp() bool {
	return a != nil && a.nw.parent == nil && a.qw.parent == nil && a.rc.parent == nil
}

// bpgOverlayUp reports interactive overlays that are drawn in the content
// layer rather than through ui.Overlay, so Web widget frames stay beneath
// them. Tooltips and decorative pointer-through layers are not included.
func (a *App) bpgOverlayUp() bool {
	if a.pal.open || a.find.open || azIgFS != nil {
		return true
	}
	if a.bpFocusActive() && a.bpS().fcExpanded && !a.bpS().fcHidden {
		return true
	}
	s := a.apS()
	return s.full && s.open && len(s.arts) > 0 || s.fullWeb != nil
}
