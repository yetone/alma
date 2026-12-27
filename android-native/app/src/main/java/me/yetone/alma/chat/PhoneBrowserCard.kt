// The phone-browser card inside the conversation, modelled on the
// in-app-browser card people already know from other assistants: a quiet
// grey card with a status line ("进行中 · 正在打开页面"), a big live
// preview of the page, and one full-width "打开浏览器" button. Tapping
// it opens the page fullscreen — black top bar with the status capsule,
// the page itself, and a floating capsule at the bottom saying who is
// driving, with 接管 / 交还 on it. No action log, no title/url rows, no
// row of little buttons: the preview IS the state, and stop / refresh /
// copy-link live in the fullscreen "…" menu.
//
// Rendered for a run of PhoneBrowser* tool parts (MessageRow's
// Group.PhoneBrowser); live state comes from phonebrowser/PhoneBrowser.kt,
// historical cards fall back to what the tool parts themselves recorded
// (no screenshot survives, so the preview says so instead of faking one).

package me.yetone.alma.chat

import androidx.compose.foundation.Image
import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.interaction.MutableInteractionSource
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.navigationBarsPadding
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.statusBarsPadding
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.layout.widthIn
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.DropdownMenu
import androidx.compose.material3.DropdownMenuItem
import androidx.compose.material3.Surface
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.asImageBitmap
import androidx.compose.ui.layout.ContentScale
import androidx.compose.ui.platform.LocalClipboardManager
import android.graphics.BitmapFactory
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.semantics.clearAndSetSemantics
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.text.AnnotatedString
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import androidx.compose.ui.viewinterop.AndroidView
import androidx.compose.ui.window.Dialog
import androidx.compose.ui.window.DialogProperties
import java.net.URI
import kotlinx.coroutines.delay
import me.yetone.alma.design.LocalDark
import me.yetone.alma.design.Spinner
import me.yetone.alma.design.Sym
import me.yetone.alma.design.Theme
import me.yetone.alma.phonebrowser.PhoneBrowser

private val TakeoverBlue = Color(0xFF0A84FF)
private val DoneGreen = Color(0xFF34C759)

private enum class BrowserPhase { Running, Done, Error, Takeover }

/** What she is doing right now, in words, from PhoneBrowser.status. */
private fun doingNow(status: String, domain: String): String = when {
    status.startsWith("正在打开") -> "正在打开页面"
    status.startsWith("页面还在加载") -> "页面加载中"
    status.startsWith("已打开") -> if (domain.isNotEmpty()) "打开了 $domain" else "打开了页面"
    status.startsWith("正在读") -> "正在读页面"
    status.startsWith("读完了") -> "读完了这一页"
    status.startsWith("正在看") -> "正在看页面上能点的东西"
    status.startsWith("正在点击") -> "正在点击"
    status.startsWith("已点击") -> "点好了，看看新页面"
    status.startsWith("正在输入") -> "正在填输入框"
    status.startsWith("已输入") -> "填好了"
    status.startsWith("正在刷") -> "正在刷页面"
    status.startsWith("正在截图") -> "正在截图"
    status.startsWith("正在返回") -> "正在返回上一页"
    status.startsWith("已交还") -> "你交还了，她接着看"
    else -> "正在看页面"
}

private fun domainOf(url: String): String =
    runCatching { URI(url).host ?: "" }.getOrDefault("").removePrefix("www.")

@Composable
internal fun PhoneBrowserCard(parts: List<Part>) {
    val live = PhoneBrowser.active || PhoneBrowser.takeover
    var expanded by remember { mutableStateOf(false) }
    val lastOutput = parts.lastOrNull {
        it.output["title"]?.string?.isNotEmpty() == true || it.output["url"]?.string?.isNotEmpty() == true
    }
    val shownTitle = if (live) PhoneBrowser.title else lastOutput?.output?.get("title")?.string ?: ""
    val shownUrl = if (live) PhoneBrowser.url
    else lastOutput?.output?.get("url")?.string ?: parts.firstOrNull()?.input?.get("url")?.string ?: ""
    val domain = domainOf(shownUrl)
    val error = parts.lastOrNull()?.output?.get("error")?.string
    val closed = parts.lastOrNull()?.toolName == "PhoneBrowserClose"

    val phase = when {
        PhoneBrowser.takeover -> BrowserPhase.Takeover
        live -> BrowserPhase.Running
        error != null && !closed -> BrowserPhase.Error
        else -> BrowserPhase.Done
    }
    val statusLine = when (phase) {
        BrowserPhase.Takeover -> "你已接管 · 她停手等着"
        BrowserPhase.Running -> "进行中 · ${doingNow(PhoneBrowser.status, domain)}"
        BrowserPhase.Error ->
            if (error?.contains("not connected", ignoreCase = true) == true ||
                error?.contains("offline", ignoreCase = true) == true
            ) "出错 · 手机浏览器没连上"
            else "出错 · 这一步没做成"
        BrowserPhase.Done -> when {
            closed -> "已完成 · 关掉了页面，登录态留着"
            shownTitle.isNotEmpty() -> "已完成 · 看了「$shownTitle」"
            domain.isNotEmpty() -> "已完成 · 看了 $domain"
            else -> "已完成"
        }
    }

    // Keep the preview live while she drives: re-draw the WebView into
    // the card's bitmap about once a second. The WebView itself stays
    // offscreen (or in the fullscreen dialog); the card shows its face.
    LaunchedEffect(live) {
        while (live) {
            PhoneBrowser.refreshPreview()
            delay(900)
        }
    }

    val dark = LocalDark.current
    Surface(
        modifier = Modifier.fillMaxWidth(),
        shape = RoundedCornerShape(24.dp),
        color = Theme.Surface.card,
        contentColor = Theme.Text.primary,
    ) {
        Column(Modifier.padding(16.dp)) {
            Row(verticalAlignment = Alignment.CenterVertically) {
                Box(
                    Modifier
                        .size(44.dp)
                        .clip(RoundedCornerShape(12.dp))
                        .background(
                            when (phase) {
                                BrowserPhase.Done -> DoneGreen.copy(alpha = if (dark) 0.22f else 0.14f)
                                BrowserPhase.Error -> Theme.Text.destructive.copy(alpha = 0.14f)
                                BrowserPhase.Takeover -> TakeoverBlue.copy(alpha = 0.14f)
                                BrowserPhase.Running -> Theme.Palette.secondary
                            },
                        ),
                    contentAlignment = Alignment.Center,
                ) {
                    when (phase) {
                        BrowserPhase.Running -> Spinner(size = 22.dp, color = Theme.Text.secondary)
                        BrowserPhase.Done -> Sym("checkmark.circle", 26.dp, DoneGreen)
                        BrowserPhase.Error -> Sym("exclamationmark.circle", 26.dp, Theme.Text.destructive)
                        BrowserPhase.Takeover -> Sym("hand.raised.fill", 22.dp, TakeoverBlue)
                    }
                }
                Spacer(Modifier.width(12.dp))
                Column(Modifier.weight(1f)) {
                    Text("浏览器", fontSize = 19.sp, fontWeight = FontWeight.SemiBold, maxLines = 1)
                    Text(
                        statusLine,
                        fontSize = 14.sp,
                        color = Theme.Text.secondary,
                        maxLines = 1,
                        overflow = TextOverflow.Ellipsis,
                    )
                }
            }
            Spacer(Modifier.height(14.dp))
            // The page, big. Live: her actual page, refreshed. Historical:
            // an honest placeholder — the screenshot was never kept.
            Box(
                Modifier
                    .fillMaxWidth()
                    .height(340.dp)
                    .clip(RoundedCornerShape(16.dp))
                    .background(if (dark) Color(0xFF101012) else Color.White),
                contentAlignment = Alignment.Center,
            ) {
                val shot = if (live) PhoneBrowser.screenshot else null
                if (shot != null) {
                    Image(
                        bitmap = shot.asImageBitmap(),
                        contentDescription = "手机浏览器当前页面",
                        modifier = Modifier.fillMaxSize(),
                        contentScale = ContentScale.Crop,
                        alignment = Alignment.TopCenter,
                    )
                } else {
                    Column(
                        horizontalAlignment = Alignment.CenterHorizontally,
                        verticalArrangement = Arrangement.spacedBy(8.dp),
                        modifier = Modifier.padding(horizontal = 24.dp),
                    ) {
                        Sym("globe", 34.dp, Theme.Text.tertiary)
                        Text(
                            shownTitle.ifEmpty { domain.ifEmpty { "手机浏览器" } },
                            fontSize = 15.sp,
                            fontWeight = FontWeight.Medium,
                            color = Theme.Text.secondary,
                            maxLines = 2,
                            overflow = TextOverflow.Ellipsis,
                        )
                        Text(
                            if (live) "页面还没加载出来" else "这一页当时没留画面，点下面打开看看",
                            fontSize = 13.sp,
                            color = Theme.Text.tertiary,
                            maxLines = 1,
                        )
                    }
                }
            }
            Spacer(Modifier.height(14.dp))
            Box(
                Modifier
                    .fillMaxWidth()
                    .height(52.dp)
                    .clip(RoundedCornerShape(26.dp))
                    .background(if (dark) Theme.Palette.secondary else Color(0xFFFAFAFC))
                    .clickable {
                        if (!live) PhoneBrowser.openForUser(shownUrl)
                        expanded = true
                    }
                    .clearAndSetSemantics { contentDescription = "打开浏览器" },
                contentAlignment = Alignment.Center,
            ) {
                Text("打开浏览器", fontSize = 16.sp, fontWeight = FontWeight.Medium)
            }
        }
    }

    if (expanded) {
        PhoneBrowserFullscreen(
            phase = phase,
            domain = domain,
            shownUrl = shownUrl,
            onDismiss = { expanded = false },
        )
    }
}

/**
 * Fullscreen: black top bar (✕ · status capsule · …), the one WebView
 * moved here whole (no reload), and the floating driver capsule at the
 * bottom. While she drives, touches on the page are swallowed — 接管
 * first, then it's yours; she stops the moment you take over, and
 * re-reads the page when you hand it back.
 */
@Composable
private fun PhoneBrowserFullscreen(
    phase: BrowserPhase,
    domain: String,
    shownUrl: String,
    onDismiss: () -> Unit,
) {
    var menuOpen by remember { mutableStateOf(false) }
    var stoppedHere by remember { mutableStateOf(false) }
    val clipboard = LocalClipboardManager.current
    val liveDomain = domainOf(PhoneBrowser.url).ifEmpty { domain }
    val phaseWord = when {
        stoppedHere -> "已停止"
        PhoneBrowser.takeover -> "你已接管"
        PhoneBrowser.active -> "进行中"
        phase == BrowserPhase.Error -> "出错"
        else -> "已完成"
    }

    Dialog(
        onDismissRequest = onDismiss,
        properties = DialogProperties(usePlatformDefaultWidth = false, decorFitsSystemWindows = false),
    ) {
        Box(Modifier.fillMaxSize().background(Color.Black)) {
            Column(Modifier.fillMaxSize()) {
                // Top bar.
                Box(
                    Modifier
                        .fillMaxWidth()
                        .background(Color.Black)
                        .statusBarsPadding()
                        .padding(horizontal = 14.dp, vertical = 10.dp),
                ) {
                    CircleBarButton("xmark", "关闭", Modifier.align(Alignment.CenterStart)) { onDismiss() }
                    Column(
                        Modifier
                            .align(Alignment.Center)
                            .widthIn(max = 260.dp)
                            .clip(RoundedCornerShape(26.dp))
                            .background(Color(0xFF2C2C2E))
                            .padding(horizontal = 22.dp, vertical = 7.dp),
                        horizontalAlignment = Alignment.CenterHorizontally,
                    ) {
                        Text(
                            "应用内浏览器",
                            color = Color.White,
                            fontSize = 16.sp,
                            fontWeight = FontWeight.SemiBold,
                            maxLines = 1,
                        )
                        Text(
                            if (liveDomain.isNotEmpty()) "$phaseWord · $liveDomain" else phaseWord,
                            color = Color(0xFFAEAEB2),
                            fontSize = 13.sp,
                            maxLines = 1,
                            overflow = TextOverflow.Ellipsis,
                        )
                    }
                    Box(Modifier.align(Alignment.CenterEnd)) {
                        CircleBarButton("ellipsis", "更多", Modifier) { menuOpen = true }
                        DropdownMenu(
                            expanded = menuOpen,
                            onDismissRequest = { menuOpen = false },
                            containerColor = Color(0xFF2C2C2E),
                        ) {
                            DropdownMenuItem(
                                text = { Text("刷新", color = Color.White) },
                                leadingIcon = { Sym("arrow.clockwise", 18.dp, Color.White) },
                                onClick = { menuOpen = false; PhoneBrowser.reload() },
                            )
                            DropdownMenuItem(
                                text = { Text("复制链接", color = Color.White) },
                                leadingIcon = { Sym("doc.on.clipboard", 18.dp, Color.White) },
                                onClick = {
                                    menuOpen = false
                                    val link = PhoneBrowser.url.ifEmpty { shownUrl }
                                    if (link.isNotEmpty()) clipboard.setText(AnnotatedString(link))
                                },
                            )
                            DropdownMenuItem(
                                text = { Text("停止操控", color = Color(0xFFFF453A)) },
                                leadingIcon = { Sym("stop.circle.fill", 18.dp, Color(0xFFFF453A)) },
                                onClick = {
                                    menuOpen = false
                                    stoppedHere = true
                                    PhoneBrowser.userStop()
                                },
                            )
                        }
                    }
                }
                // The page itself.
                Box(Modifier.weight(1f).fillMaxWidth().background(Color.White)) {
                    AndroidView(
                        factory = { _ ->
                            val wv = PhoneBrowser.ensureWebView()
                            PhoneBrowser.detach(wv)
                            wv
                        },
                        modifier = Modifier.fillMaxSize(),
                        onRelease = { wv ->
                            PhoneBrowser.detach(wv)
                            PhoneBrowser.layoutOffscreen(wv)
                            PhoneBrowser.refreshPreview()
                        },
                    )
                    if (PhoneBrowser.active && !PhoneBrowser.takeover && !stoppedHere) {
                        // She is driving: swallow page touches so a stray
                        // tap doesn't fight her. 接管 hands the page over.
                        Box(
                            Modifier
                                .fillMaxSize()
                                .clickable(
                                    interactionSource = remember { MutableInteractionSource() },
                                    indication = null,
                                ) {},
                        )
                    }
                }
            }
            // Floating driver capsule.
            Row(
                Modifier
                    .align(Alignment.BottomCenter)
                    .fillMaxWidth()
                    .navigationBarsPadding()
                    .padding(horizontal = 16.dp)
                    .padding(bottom = 16.dp)
                    .clip(RoundedCornerShape(32.dp))
                    .background(Color(0xF21C1C1E))
                    .padding(start = 10.dp, end = 8.dp, top = 8.dp, bottom = 8.dp),
                verticalAlignment = Alignment.CenterVertically,
            ) {
                AlmaAvatar()
                Spacer(Modifier.width(12.dp))
                Text(
                    when {
                        stoppedHere -> "已停止操控"
                        PhoneBrowser.takeover -> "你正在操作浏览器"
                        PhoneBrowser.active -> "Alma正在使用浏览器"
                        else -> "Alma用完了浏览器"
                    },
                    color = Color.White,
                    fontSize = 16.sp,
                    fontWeight = FontWeight.Medium,
                    maxLines = 1,
                    modifier = Modifier.weight(1f),
                )
                Box(
                    Modifier
                        .height(44.dp)
                        .clip(RoundedCornerShape(22.dp))
                        .background(TakeoverBlue)
                        .clickable {
                            stoppedHere = false
                            if (PhoneBrowser.takeover) PhoneBrowser.handBack()
                            else PhoneBrowser.userTakeover()
                        }
                        .padding(horizontal = 22.dp)
                        .clearAndSetSemantics {
                            contentDescription = if (PhoneBrowser.takeover) "交还" else "接管"
                        },
                    contentAlignment = Alignment.Center,
                ) {
                    Text(
                        if (PhoneBrowser.takeover) "交还" else "接管",
                        color = Color.White,
                        fontSize = 16.sp,
                        fontWeight = FontWeight.SemiBold,
                    )
                }
            }
        }
    }
}

/** Her face in the driver capsule. */
@Composable
private fun AlmaAvatar() {
    val context = LocalContext.current
    val face = remember {
        runCatching {
            BitmapFactory.decodeResource(context.resources, me.yetone.alma.R.drawable.mascot_still).asImageBitmap()
        }.getOrNull()
    }
    Box(
        Modifier.size(44.dp).clip(CircleShape).background(Color.White),
        contentAlignment = Alignment.Center,
    ) {
        if (face != null) {
            Image(face, contentDescription = null, modifier = Modifier.fillMaxSize(), contentScale = ContentScale.Crop)
        } else {
            Sym("globe", 22.dp, Color(0xFF8E8E93))
        }
    }
}

@Composable
private fun CircleBarButton(symbol: String, label: String, modifier: Modifier, onClick: () -> Unit) {
    Box(
        modifier
            .size(48.dp)
            .clip(CircleShape)
            .background(Color(0xFF2C2C2E))
            .clickable { onClick() }
            .clearAndSetSemantics { contentDescription = label },
        contentAlignment = Alignment.Center,
    ) {
        Sym(symbol, 19.dp, Color.White)
    }
}
