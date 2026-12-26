// The phone's own browser, driven by Alma through the PhoneBrowser* tools.
//
// She thinks on the server (cloud or computer); the page loads here, in a
// WebView on the phone's network with the phone's sign-ins. Commands arrive
// on /ws/phone-browser over the same Backend tunnel as everything else
// (electron/phone-browser-hub.ts is the other end); results go back the
// same way. The chat card (chat/PhoneBrowserCard.kt) renders this object's
// state inside the conversation, where the user can watch, take over, or
// stop her. Cookies live in the WebView's own store on this phone and are
// never uploaded; the server only receives page text and screenshots.
//
// Passwords and codes are the user's to type: Type refuses password fields,
// ReadDom never reports their values, and takeover pauses her at once.

package me.yetone.alma.phonebrowser

import android.annotation.SuppressLint
import android.app.Notification
import android.app.NotificationChannel
import android.app.NotificationManager
import android.app.PendingIntent
import android.app.Service
import android.content.Context
import android.content.Intent
import android.content.pm.ServiceInfo
import android.graphics.Bitmap
import android.graphics.Canvas
import android.os.Build
import android.os.IBinder
import android.util.Base64
import android.view.View
import android.view.ViewGroup
import android.webkit.CookieManager
import android.webkit.WebChromeClient
import android.webkit.WebResourceRequest
import android.webkit.WebView
import android.webkit.WebViewClient
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import androidx.core.app.NotificationCompat
import androidx.core.app.ServiceCompat
import java.io.ByteArrayOutputStream
import kotlin.coroutines.resume
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.Job
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.delay
import kotlinx.coroutines.isActive
import kotlinx.coroutines.launch
import kotlinx.coroutines.suspendCancellableCoroutine
import kotlinx.coroutines.sync.Mutex
import kotlinx.coroutines.sync.withLock
import kotlinx.coroutines.withContext
import kotlinx.coroutines.withTimeoutOrNull
import me.yetone.alma.networking.Backend
import me.yetone.alma.networking.BackendSocket
import me.yetone.alma.relay.SocketMessage
import me.yetone.alma.support.JsonValue
import me.yetone.alma.support.Log
import me.yetone.alma.support.Platform
import org.json.JSONObject

object PhoneBrowser {
    // ---- state the chat card renders ----
    var active by mutableStateOf(false)
        private set
    var status by mutableStateOf("未开始")
        private set
    var title by mutableStateOf("")
        private set
    var url by mutableStateOf("")
        private set
    var log by mutableStateOf<List<String>>(emptyList())
        private set
    var screenshot by mutableStateOf<Bitmap?>(null)
        private set
    var takeover by mutableStateOf(false)
        private set
    var connected by mutableStateOf(false)
        private set

    private var stopped = false
    private var webView: WebView? = null
    private var pageWaiter: ((Boolean) -> Unit)? = null
    private val scope = CoroutineScope(SupervisorJob() + Dispatchers.Main)
    private val execMutex = Mutex()
    private var connJob: Job? = null
    private var backend: Backend? = null

    private fun note(line: String) {
        log = (log + line).takeLast(30)
    }

    // ---- connection ----

    /** Called from AppModel.connect() with the current backend; safe to call again on switch. */
    fun attach(b: Backend) {
        if (backend === b && connJob?.isActive == true) return
        backend = b
        connJob?.cancel()
        connJob = scope.launch { connectLoop(b) }
    }

    private suspend fun connectLoop(b: Backend) {
        var waitMs = 1_000L
        while (scope.isActive && backend === b) {
            var socket: BackendSocket? = null
            try {
                socket = b.socket("/ws/phone-browser")
                connected = true
                waitMs = 1_000L
                socket.send(JsonValue.Obj(mapOf("type" to JsonValue.Str("hello"), "client" to JsonValue.Str("android"), "phoneBrowser" to JsonValue.Num(1.0))).text)
                for (m in socket.messages) {
                    val text = (m as? SocketMessage.Text)?.text ?: continue
                    val json = JsonValue.parse(text) ?: continue
                    if (json["type"]?.string != "cmd") continue
                    val id = json["id"]?.string ?: continue
                    val action = json["action"]?.string ?: continue
                    val args = json["args"] ?: JsonValue.Obj(emptyMap())
                    // One command at a time, in order; the reply goes back on this socket.
                    val s = socket
                    scope.launch {
                        val result = execMutex.withLock { execute(action, args) }
                        runCatching { s.send(resultJson(id, result)) }
                    }
                }
            } catch (_: Throwable) {
                // Relay hiccup / backend switched: fall through to redial.
            } finally {
                connected = false
                runCatching { socket?.close() }
            }
            if (backend !== b) return
            delay(waitMs)
            waitMs = minOf(waitMs * 2, 15_000L)
        }
    }

    private fun resultJson(id: String, r: ExecResult): String {
        val o = linkedMapOf<String, JsonValue>(
            "type" to JsonValue.Str("result"),
            "id" to JsonValue.Str(id),
            "ok" to JsonValue.Bool(r.error == null),
        )
        if (r.error != null) o["error"] = JsonValue.Str(r.error) else o["data"] = JsonValue.Obj(r.data)
        return JsonValue.Obj(o).text
    }

    // ---- user controls (chat card) ----

    fun userTakeover() {
        takeover = true
        status = "你已接管，她停手等着"
        note("你接管了浏览器")
    }

    fun handBack() {
        takeover = false
        status = if (active) "已交还给她" else "未开始"
        note("交还给她")
        // She re-reads the page before her next move: whatever the user
        // did while driving (login, scroll, a different page entirely)
        // becomes her picture of where things stand. Holding execMutex
        // makes her next command queue behind this read.
        scope.launch {
            execMutex.withLock {
                val wv = webView ?: return@withLock
                runCatching {
                    val o = parseObj(eval(wv, READ_SCRIPT))
                    url = o?.get("url")?.string ?: wv.url ?: url
                    title = o?.get("title")?.string ?: wv.title ?: title
                    note("交还后重读了页面「${title.ifEmpty { url }}」")
                }
                refreshScreenshot()
            }
        }
    }

    /** The chat card's live preview: redraw the page into [screenshot]. */
    fun refreshPreview() = refreshScreenshot()

    /** Fullscreen "…" menu: reload the page she's on. */
    fun reload() {
        webView?.reload()
        note("刷新了页面")
    }

    /**
     * The user tapped 打开浏览器 on a card that isn't live (finished or
     * historical): show them that page, under their hands. Takeover is
     * set so she never fights them for it; a live session is untouched.
     */
    fun openForUser(pageUrl: String) {
        if (active || takeover) return
        val wv = ensureWebView()
        val current = wv.url.orEmpty()
        takeover = true
        active = true
        stopped = false
        status = "你已接管，她停手等着"
        if ((current.isEmpty() || current == "about:blank") &&
            (pageUrl.startsWith("http://") || pageUrl.startsWith("https://"))
        ) {
            url = pageUrl
            wv.loadUrl(pageUrl)
        }
    }

    fun userStop() {
        stopped = true
        takeover = false
        active = false
        status = "已停止"
        note("你停止了操控")
        webView?.stopLoading()
        PhoneBrowserService.stop(Platform.context)
    }

    // ---- WebView ----

    @SuppressLint("SetJavaScriptEnabled")
    fun ensureWebView(): WebView {
        webView?.let { return it }
        val ctx = Platform.context
        val wv = WebView(ctx)
        wv.settings.apply {
            javaScriptEnabled = true
            domStorageEnabled = true
            databaseEnabled = true
            loadWithOverviewMode = true
            useWideViewPort = true
            builtInZoomControls = true
            displayZoomControls = false
            mediaPlaybackRequiresUserGesture = false
            // A phone browser, honestly: keep the default mobile UA, minus the
            // "; wv" WebView marker that some sites use to serve a stub page.
            userAgentString = userAgentString.replace("; wv", "")
        }
        CookieManager.getInstance().setAcceptCookie(true)
        CookieManager.getInstance().setAcceptThirdPartyCookies(wv, true)
        wv.webChromeClient = object : WebChromeClient() {
            override fun onReceivedTitle(view: WebView?, t: String?) {
                if (!t.isNullOrEmpty()) title = t
            }
        }
        wv.webViewClient = object : WebViewClient() {
            override fun shouldOverrideUrlLoading(view: WebView?, request: WebResourceRequest?): Boolean {
                val u = request?.url ?: return false
                val scheme = u.scheme?.lowercase()
                if (scheme == "http" || scheme == "https" || scheme == "about" || scheme == "data" || scheme == "blob") return false
                // douyin://, xiaohongshu://, intent:// … stay in the WebView and
                // read the mobile page instead of bouncing into the native app.
                note("拦下了跳 app 的链接（$scheme://），留在浏览器里")
                return true
            }

            override fun onPageFinished(view: WebView?, finishedUrl: String?) {
                url = finishedUrl ?: view?.url ?: url
                title = view?.title ?: title
                CookieManager.getInstance().flush()
                pageWaiter?.invoke(true)
                pageWaiter = null
                refreshScreenshot()
            }
        }
        // Offscreen layout so pages render (and screenshots work) before the
        // card or the fullscreen view ever attaches it.
        layoutOffscreen(wv)
        webView = wv
        return wv
    }

    fun layoutOffscreen(wv: WebView) {
        val w = 1080
        val h = 1920
        wv.measure(
            View.MeasureSpec.makeMeasureSpec(w, View.MeasureSpec.EXACTLY),
            View.MeasureSpec.makeMeasureSpec(h, View.MeasureSpec.EXACTLY),
        )
        wv.layout(0, 0, w, h)
    }

    /** Detach from any parent (card/fullscreen hand the one WebView around). */
    fun detach(wv: WebView) {
        (wv.parent as? ViewGroup)?.removeView(wv)
    }

    private fun refreshScreenshot() {
        val wv = webView ?: return
        if (wv.width == 0 || wv.height == 0) layoutOffscreen(wv)
        runCatching {
            val scale = 540f / wv.width.coerceAtLeast(1)
            val bmp = Bitmap.createBitmap(540, (wv.height * scale).toInt().coerceIn(200, 1200), Bitmap.Config.ARGB_8888)
            val canvas = Canvas(bmp)
            canvas.scale(scale, scale)
            wv.draw(canvas)
            screenshot = bmp
        }
    }

    private fun screenshotBase64(): Triple<String, Int, Int>? {
        refreshScreenshot()
        val bmp = screenshot ?: return null
        val out = ByteArrayOutputStream()
        bmp.compress(Bitmap.CompressFormat.JPEG, 70, out)
        return Triple(Base64.encodeToString(out.toByteArray(), Base64.NO_WRAP), bmp.width, bmp.height)
    }

    // ---- command execution (main thread) ----

    private data class ExecResult(val data: Map<String, JsonValue> = emptyMap(), val error: String? = null)

    private fun err(msg: String) = ExecResult(error = msg)
    private fun ok(vararg pairs: Pair<String, JsonValue>) = ExecResult(data = mapOf(*pairs))
    private fun s(v: String?) = JsonValue.Str(v ?: "")

    private suspend fun execute(action: String, args: JsonValue): ExecResult = withContext(Dispatchers.Main) {
        if (action != "open" && action != "close") {
            if (stopped) return@withContext err("The user stopped the phone browser. Do not retry until they ask again; a fresh PhoneBrowserOpen starts a new session.")
            if (takeover) return@withContext err("The user has taken over the phone browser and is driving it themselves. Wait for them to hand it back; do not act on the page meanwhile.")
        }
        val wv = ensureWebView()
        try {
            when (action) {
                "open" -> {
                    val target = args["url"]?.string ?: return@withContext err("PhoneBrowserOpen needs a url")
                    stopped = false
                    takeover = false
                    active = true
                    status = "正在打开…"
                    note("打开 $target")
                    PhoneBrowserService.start(Platform.context, target)
                    val loaded = withTimeoutOrNull(30_000) {
                        suspendCancellableCoroutine<Boolean> { cont ->
                            pageWaiter = { ok -> if (cont.isActive) cont.resume(ok) }
                            wv.loadUrl(target)
                        }
                    }
                    delay(900) // let the page settle / redirect chains land
                    url = wv.url ?: target
                    title = wv.title ?: ""
                    status = if (loaded == null) "页面还在加载，先读读看" else "已打开"
                    note("已打开「${title.ifEmpty { url }}」")
                    refreshScreenshot()
                    ok("url" to s(url), "title" to s(title))
                }
                "read" -> {
                    status = "正在读页面…"
                    val raw = eval(wv, READ_SCRIPT)
                    val o = parseObj(raw)
                    val text = o?.get("text")?.string ?: ""
                    val truncated = text.length > 30_000
                    url = o?.get("url")?.string ?: wv.url ?: url
                    title = o?.get("title")?.string ?: wv.title ?: title
                    status = "读完了"
                    note("读了页面（${text.length} 字）")
                    refreshScreenshot()
                    ok(
                        "url" to s(url), "title" to s(title),
                        "markdown" to s(if (truncated) text.take(30_000) else text),
                        "truncated" to JsonValue.Bool(truncated),
                    )
                }
                "readDom" -> {
                    status = "正在看页面…"
                    val raw = eval(wv, READ_DOM_SCRIPT)
                    val o = parseObj(raw)
                    url = o?.get("url")?.string ?: wv.url ?: url
                    title = o?.get("title")?.string ?: wv.title ?: title
                    note("列了页面上可点的东西")
                    ok("url" to s(url), "title" to s(title), "elements" to s(o?.get("elements")?.string ?: "[]"))
                }
                "click" -> {
                    val selector = args["selector"]?.string ?: return@withContext err("PhoneBrowserClick needs a selector")
                    status = "正在点击…"
                    val raw = eval(wv, clickScript(selector))
                    val o = parseObj(raw)
                    if (o?.get("ok")?.bool != true) {
                        val why = o?.get("error")?.string ?: "element not found"
                        note("没点成：$why")
                        return@withContext err("Click failed: $why (selector: $selector). Re-read the DOM and try another selector.")
                    }
                    note("点击了 ${o["label"]?.string?.take(40) ?: selector}")
                    delay(1_400)
                    url = wv.url ?: url
                    title = wv.title ?: title
                    status = "已点击"
                    refreshScreenshot()
                    ok("success" to JsonValue.Bool(true), "url" to s(url), "title" to s(title))
                }
                "type" -> {
                    val selector = args["selector"]?.string ?: return@withContext err("PhoneBrowserType needs a selector")
                    val text = args["text"]?.string ?: ""
                    val enter = args["pressEnter"]?.bool == true
                    status = "正在输入…"
                    val raw = eval(wv, typeScript(selector, text, enter))
                    val o = parseObj(raw)
                    if (o?.get("ok")?.bool != true) {
                        val why = o?.get("error")?.string ?: "element not found"
                        note("没填成：$why")
                        return@withContext err("Type failed: $why (selector: $selector)")
                    }
                    // Never log the typed text itself into the visible流水.
                    note("填了输入框（${text.length} 字）${if (enter) "并回车" else ""}")
                    delay(if (enter) 1_600 else 500)
                    url = wv.url ?: url
                    title = wv.title ?: title
                    status = "已输入"
                    refreshScreenshot()
                    ok("success" to JsonValue.Bool(true))
                }
                "scroll" -> {
                    status = "正在刷页面…"
                    val dy = args["dy"]?.double?.toInt() ?: 700
                    val raw = eval(wv, "(function(){window.scrollBy(0,$dy);return JSON.stringify({y:Math.round(window.scrollY)});})()")
                    delay(700)
                    note(if (dy >= 0) "往下刷了刷" else "往上刷了刷")
                    refreshScreenshot()
                    ok("success" to JsonValue.Bool(true), "scrollY" to JsonValue.Num(parseObj(raw)?.get("y")?.double ?: 0.0))
                }
                "screenshot" -> {
                    status = "正在截图…"
                    delay(250)
                    val shot = screenshotBase64() ?: return@withContext err("Screenshot failed: page not rendered yet")
                    note("截了张图")
                    ok(
                        "image_base64" to s(shot.first),
                        "width" to JsonValue.Num(shot.second.toDouble()),
                        "height" to JsonValue.Num(shot.third.toDouble()),
                        "url" to s(wv.url ?: url), "title" to s(wv.title ?: title),
                    )
                }
                "back" -> {
                    status = "正在返回…"
                    if (!wv.canGoBack()) return@withContext ok("success" to JsonValue.Bool(false), "url" to s(wv.url ?: url), "title" to s(wv.title ?: title))
                    wv.goBack()
                    delay(1_200)
                    url = wv.url ?: url
                    title = wv.title ?: title
                    note("返回上一页")
                    refreshScreenshot()
                    ok("success" to JsonValue.Bool(true), "url" to s(url), "title" to s(title))
                }
                "close" -> {
                    wv.loadUrl("about:blank")
                    active = false
                    takeover = false
                    status = "已关闭（登录态保留）"
                    note("关闭了页面")
                    PhoneBrowserService.stop(Platform.context)
                    ok("closed" to JsonValue.Bool(true))
                }
                else -> err("Unknown phone browser action: $action")
            }
        } catch (e: Throwable) {
            Log.app.error("phone-browser $action failed: ${e.message}")
            err("Phone browser \"$action\" failed on the phone: ${e.message}")
        }
    }

    private suspend fun eval(wv: WebView, script: String): String? =
        withTimeoutOrNull(15_000) {
            suspendCancellableCoroutine { cont ->
                wv.evaluateJavascript(script) { value -> if (cont.isActive) cont.resume(value) }
            }
        }

    /** evaluateJavascript returns a JSON-encoded string; unwrap one layer. */
    private fun parseObj(raw: String?): JsonValue? {
        if (raw.isNullOrEmpty() || raw == "null") return null
        val inner = JsonValue.parse(raw)?.string ?: raw
        return JsonValue.parse(inner)
    }

    private fun q(v: String): String = JSONObject.quote(v)

    private fun clickScript(selector: String) = """
        (function(){
          var el=document.querySelector(${q(selector)});
          if(!el) return JSON.stringify({ok:false,error:'no element matches'});
          el.scrollIntoView({block:'center'});
          var label=(el.innerText||el.value||el.getAttribute('aria-label')||el.tagName||'').trim().slice(0,60);
          el.click();
          return JSON.stringify({ok:true,label:label});
        })()
    """.trimIndent()

    private fun typeScript(selector: String, text: String, enter: Boolean) = """
        (function(){
          var el=document.querySelector(${q(selector)});
          if(!el) return JSON.stringify({ok:false,error:'no element matches'});
          if((el.type||'').toLowerCase()==='password')
            return JSON.stringify({ok:false,error:'password field: the user types passwords themselves — stop and ask them to take over and log in'});
          el.focus();
          var proto = el.tagName==='TEXTAREA' ? HTMLTextAreaElement.prototype : HTMLInputElement.prototype;
          var setter = Object.getOwnPropertyDescriptor(proto,'value');
          if(setter && setter.set) setter.set.call(el, ${q(text)}); else el.value=${q(text)};
          el.dispatchEvent(new Event('input',{bubbles:true}));
          el.dispatchEvent(new Event('change',{bubbles:true}));
          ${if (enter) "el.dispatchEvent(new KeyboardEvent('keydown',{key:'Enter',code:'Enter',keyCode:13,bubbles:true})); el.dispatchEvent(new KeyboardEvent('keyup',{key:'Enter',code:'Enter',keyCode:13,bubbles:true}));" else ""}
          return JSON.stringify({ok:true});
        })()
    """.trimIndent()

    private const val READ_SCRIPT = """
        (function(){
          var t=(document.body?document.body.innerText:'')||'';
          t=t.replace(/\n{3,}/g,'\n\n').trim();
          return JSON.stringify({url:location.href,title:document.title||'',text:t});
        })()
    """

    private const val READ_DOM_SCRIPT = """
        (function(){
          function sel(el){
            if(el.id) return '#'+CSS.escape(el.id);
            var parts=[],n=el;
            while(n&&n.nodeType===1&&parts.length<4){
              var p=n.tagName.toLowerCase();
              if(n.className&&typeof n.className==='string'){
                var c=n.className.trim().split(/\s+/).filter(Boolean).slice(0,2);
                if(c.length) p+='.'+c.map(function(x){return CSS.escape(x);}).join('.');
              }
              var parent=n.parentElement;
              if(parent){
                var sib=[].filter.call(parent.children,function(x){return x.tagName===n.tagName;});
                if(sib.length>1) p+=':nth-of-type('+(sib.indexOf(n)+1)+')';
              }
              parts.unshift(p); n=parent;
            }
            return parts.join(' > ');
          }
          var out=[];
          var els=document.querySelectorAll('a,button,input,textarea,select,[role=button],[onclick]');
          for(var i=0;i<els.length&&out.length<120;i++){
            var el=els[i],r=el.getBoundingClientRect();
            if(r.width===0&&r.height===0) continue;
            var type=(el.type||'').toLowerCase();
            out.push({
              tag:el.tagName.toLowerCase(),
              type:type||undefined,
              text:((el.innerText||el.value&&type!=='password'?el.innerText||'':'')+'').trim().slice(0,80),
              placeholder:el.placeholder||undefined,
              ariaLabel:el.getAttribute('aria-label')||undefined,
              href:el.href||undefined,
              selector:sel(el)
            });
          }
          return JSON.stringify({url:location.href,title:document.title||'',elements:JSON.stringify(out)});
        })()
    """
}

/** Keeps the process (and the WebView + socket) alive while she is driving. */
class PhoneBrowserService : Service() {
    override fun onBind(intent: Intent?): IBinder? = null

    override fun onStartCommand(intent: Intent?, flags: Int, startId: Int): Int {
        val page = intent?.getStringExtra("page").orEmpty()
        val channelId = "phone-browser"
        val nm = getSystemService(NotificationManager::class.java)
        nm.createNotificationChannel(NotificationChannel(channelId, "手机浏览器", NotificationManager.IMPORTANCE_LOW))
        val open = PendingIntent.getActivity(
            this, 0,
            packageManager.getLaunchIntentForPackage(packageName),
            PendingIntent.FLAG_UPDATE_CURRENT or PendingIntent.FLAG_IMMUTABLE,
        )
        val n: Notification = NotificationCompat.Builder(this, channelId)
            .setSmallIcon(android.R.drawable.ic_dialog_info)
            .setContentTitle("她正在用你的手机浏览器")
            .setContentText(page.ifEmpty { "操控中，点开看卡片" })
            .setContentIntent(open)
            .setOngoing(true)
            .build()
        val type = if (Build.VERSION.SDK_INT >= 29) ServiceInfo.FOREGROUND_SERVICE_TYPE_DATA_SYNC else 0
        runCatching { ServiceCompat.startForeground(this, NOTIFICATION_ID, n, type) }
        return START_STICKY
    }

    companion object {
        private const val NOTIFICATION_ID = 4711

        fun start(ctx: Context, page: String) {
            runCatching {
                ctx.startForegroundService(Intent(ctx, PhoneBrowserService::class.java).putExtra("page", page))
            }
        }

        fun stop(ctx: Context) {
            runCatching { ctx.stopService(Intent(ctx, PhoneBrowserService::class.java)) }
        }
    }
}
