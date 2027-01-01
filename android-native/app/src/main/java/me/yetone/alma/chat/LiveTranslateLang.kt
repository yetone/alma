package me.yetone.alma.chat

// Which language a block of an agent's reply is in, and whether live
// translation sends it to the computer: a port of proseOf, detectLiveLang,
// liveLangIs, sameFamily and shouldTranslate in electron/live-translate.ts,
// which must decide the same for every block (LiveTranslateLangTest runs the
// server's table). The server still decides too and says "skipped"; deciding
// here first means a block already in the target is never asked for, so it
// never shimmers as if it were being translated.
//
// JavaScript's \w, \d, \s and \b (no `u` flag) are ASCII, or JS's own
// whitespace set, while java.util.regex on Android (ICU) reads them as
// Unicode: every one is spelled out below.

object LiveLangDetect {
    /** Blocks with nothing to translate: code, a command, a URL, an identifier, an error line. */
    const val NONE = "none"

    // Simplified / Traditional pairs of common characters that differ.
    private const val ZH_PAIRS = "这這个個们們说說时時为為会會来來对對发發后後过過还還问問题題应應该該实實现現点點开開关關经經样樣么麼进進种種动動让讓没沒从從两兩话話认認东東长長车車门門马馬书書见見专專业業务務网網络絡页頁设設计計机機电電脑腦请請输輸选選择擇项項错錯误誤显顯执執码碼线線将將层層数數据據库庫测測试試档檔处處运運环環变變载載写寫读讀删刪复複制製盘盤储儲连連断斷缓緩图圖标標签簽帮幫难難简簡体體万萬与與产產级級节節结結构構组組里裡闪閃烁爍广廣爱愛无無听聽观觀华華国國学學气氣汉漢语語记記备備统統调調报報战戰钟鐘旧舊买買卖賣钱錢银銀闭閉间間闻聞际際视視览覽历歷压壓达達远遠适適递遞边邊链鏈键鍵锁鎖频頻颜顏风風飞飛验驗区區单單头頭导導尽盡属屬币幣师師带帶废廢张張归歸当當录錄态態总總扩擴扫掃护護换換损損权權杂雜条條极極检檢欢歡毕畢汇匯浏瀏灵靈热熱状狀独獨画畫监監础礎确確离離积積称稱稳穩类類紧緊红紅纪紀约約纯純纸紙练練细細终終绑綁给給绝絕继繼续續维維编編缩縮职職联聯胜勝艺藝获獲营營虑慮虽雖补補装裝规規觉覺订訂训訓议議讲講许許论論访訪证證评評识識词詞译譯详詳课課谁誰谈談谢謝负負质質购購费費资資转轉轮輪软軟轻輕较較辑輯违違释釋钮鈕销銷阅閱队隊阶階险險随隨隐隱静靜顶頂顺順须須预預领領馈饋驱驅"
    private val zhHans = HashSet<Int>()
    private val zhHant = HashSet<Int>()

    init {
        var i = 0
        while (i + 1 < ZH_PAIRS.length) {
            zhHans += ZH_PAIRS[i].code
            zhHant += ZH_PAIRS[i + 1].code
            i += 2
        }
    }

    private val stopwords: Map<String, Set<String>> = mapOf(
        "en" to "the a an and or of to in is are was were be it this that for with on as at by from not but if you we i can will so do does have has".split(" ").toSet(),
        "es" to "el la los las y o de del que en es son un una por para con no se lo su al como más pero".split(" ").toSet(),
        "fr" to "le la les et ou de des du que en est sont un une pour avec ne pas se ce qui dans au aux sur mais".split(" ").toSet(),
        "de" to "der die das und oder zu ist sind ein eine nicht mit von den dem des auf für auch sich es im aber wenn".split(" ").toSet(),
        "vi" to "và của là trong không có được cho với này đó một các đã sẽ khi người tôi bạn".split(" ").toSet(),
    )

    // JavaScript's \s (WhiteSpace and LineTerminator).
    private const val WS = "\\t\\n\\u000B\\f\\r \\u00A0\\u1680\\u2000-\\u200A\\u2028\\u2029\\u202F\\u205F\\u3000\\uFEFF"
    private const val S = "[$WS]"
    private const val NS = "[^$WS]"
    private const val W = "[A-Za-z0-9_]"
    // JavaScript's \b: between an ASCII word character and anything else.
    private const val B = "(?:(?<=$W)(?!$W)|(?<!$W)(?=$W))"

    private fun re(pattern: String, vararg options: RegexOption) = Regex(pattern, options.toSet())

    private val command = re(
        "^\\$?$S*(?:sudo$S+)?(?:pnpm|npm|npx|yarn|bun|bunx|git|go|cargo|rustc|make|cd|ls|cat|rm|mv|cp|mkdir|curl|wget|python3?|pip3?|node|deno|brew|docker|kubectl|ssh|scp|xcodebuild|xcrun|swift|gradle|\\./gradlew|\\./$NS+)$S",
    )
    // A sentence ends in one of these; a command line does not (its dots are in paths).
    private val sentenceEnd = re("[.!?](?:$S|\\z)|[。！？]")
    private val errorLine = re(
        "^(?:[A-Z]$W*(?:Error|Exception)|Error|panic|fatal|FATAL|ERROR|WARN(?:ING)?|Traceback|E[0-9]{3,}|npm ERR!)(?::|$S\\(|$S*\\z)",
    )
    private val listMarker = re("^$S*(?:[-*+]|[0-9]+[.)])$S+")

    private val prose: List<Regex> = listOf(
        re("```[\\s\\S]*?(?:```|\\z)"),
        re("`[^`\\n]*`?"),
        re("<[^>\\n]+>"),
        re("\\]\\([^)$WS]*\\)"),
        re("$B[a-zA-Z][a-zA-Z0-9+.-]*://$NS+"),
        re("$B[wW][wW][wW]\\.$NS+"),
        re("$NS+@$NS+\\.$W+"),
        re("(?:~|\\.{1,2})?/?(?:[A-Za-z0-9_.@-]+/)+[A-Za-z0-9_.@-]*"), // paths: a/b, ./x, ~/y/z
        re(
            "$B[A-Za-z0-9_-]+\\.(?:ts|tsx|js|mjs|jsx|go|swift|kt|kts|py|rs|json|ya?ml|toml|md|sh|css|html|sql|txt|log|lock|plist|xml|gradle)$B",
            RegexOption.IGNORE_CASE,
        ),
        re("$B[A-Za-z_$][A-Za-z0-9_$]*(?:\\.[A-Za-z_$][A-Za-z0-9_$]*)+(?:\\(\\))?"), // a.b.c, obj.method()
        re("$B[A-Za-z_$][A-Za-z0-9_$]*\\(\\)"), // fn()
        re("$B$W*_$W+$B"), // snake_case, SCREAMING_CASE
        re("$B[a-z]+[A-Z][A-Za-z0-9]*$B"), // camelCase
        re("$B[A-Z][a-z0-9]+(?:[A-Z]+[a-z0-9]*)+$B"), // PascalCase words, MenuUITests
        re("(?:^|$S)--?[A-Za-z0-9_-]+"), // flags
        re("${B}v?[0-9]+(?:\\.[0-9]+)+$B"), // versions
        // `^` with the m flag: after any of JavaScript's line terminators (Java's MULTILINE takes \r\n as one).
        re("(?:\\A|(?<=[\\n\\r\\u2028\\u2029]))$S*(?:#{1,6}|>+|[-*+]|[0-9]+[.)])$S+"),
        re("[*_~|]"),
    )

    private fun isJsSpace(c: Char) = c in "\t\n\u000B\u000C\r       　﻿" || c in ' '..' '

    /** String.prototype.trim: JavaScript's whitespace, not Kotlin's. */
    private fun jsTrim(s: String) = s.trim { isJsSpace(it) }

    private fun isAsciiWord(c: Int) = c in 'a'.code..'z'.code || c in 'A'.code..'Z'.code || c in '0'.code..'9'.code || c == '_'.code

    /** The block with what is never translated taken out: code, URLs, paths, identifiers, markdown marks. */
    fun proseOf(block: String): String {
        var s = block
        for (r in prose) s = r.replace(s, " ")
        return s
    }

    /**
     * The language of one block, by counting characters per Unicode script:
     * "zh", "zh-Hans", "zh-Hant", "ja", "ko", "en", "es", "fr", "de", or
     * [NONE]. "zh" is Chinese with nothing that tells Simplified from
     * Traditional.
     */
    fun detect(block: String): String {
        val text = jsTrim(block)
        if (text.isEmpty() || text.startsWith("```")) return NONE
        val firstLine = listMarker.replaceFirst(text.split("\n")[0], "")
        if (!text.contains('\n') &&
            ((command.containsMatchIn(firstLine) && !sentenceEnd.containsMatchIn(firstLine)) || errorLine.containsMatchIn(firstLine))
        ) return NONE

        val prose = proseOf(text)
        var han = 0; var kana = 0; var hangul = 0; var latin = 0; var hans = 0; var hant = 0
        var i = 0
        while (i < prose.length) {
            val c = prose.codePointAt(i)
            i += Character.charCount(c)
            when (Character.UnicodeScript.of(c)) {
                Character.UnicodeScript.HAN -> {
                    han++
                    if (c in zhHans) hans++ else if (c in zhHant) hant++
                }
                Character.UnicodeScript.HIRAGANA, Character.UnicodeScript.KATAKANA -> if (c != 'ー'.code && c != '・'.code) kana++
                Character.UnicodeScript.HANGUL -> hangul++
                Character.UnicodeScript.LATIN -> latin++
                else -> {}
            }
        }
        val cjk = han + kana + hangul
        val words = words(prose.lowercase())
        if (cjk == 0 && words.isEmpty()) return NONE

        // About three Latin letters weigh as one CJK character (an English word
        // is ~5 letters, a Chinese one 1–2 characters).
        if (cjk > 0 && cjk / (cjk + latin / 3.0) >= 0.5) {
            if (hangul >= cjk / 2.0) return "ko"
            if (kana >= 2 && kana >= (han + kana) * 0.1) return "ja"
            if (hans > hant) return "zh-Hans"
            if (hant > hans) return "zh-Hant"
            return if (kana > 0) "ja" else "zh"
        }
        val score = linkedMapOf("en" to 0, "es" to 0, "fr" to 0, "de" to 0)
        for (w in words) for (k in score.keys) if (w in stopwords.getValue(k)) score[k] = score.getValue(k) + 1
        var best = "en"
        for (k in listOf("es", "fr", "de")) if (score.getValue(k) > score.getValue(best)) best = k
        if (prose.any { it in "äöüßÄÖÜ" } && best != "de" && score.getValue("de") >= score.getValue(best) - 1) best = "de"
        return best
    }

    /**
     * `/\p{Script=Latin}{2,}|\bi\b|\ba\b/gu`: runs of two or more Latin
     * letters, and "i" or "a" standing alone.
     */
    private fun words(s: String): List<String> {
        val out = ArrayList<String>()
        var i = 0
        while (i < s.length) {
            var j = i
            var n = 0
            while (j < s.length) {
                val c = s.codePointAt(j)
                if (Character.UnicodeScript.of(c) != Character.UnicodeScript.LATIN) break
                j += Character.charCount(c)
                n++
            }
            if (n >= 2) { out += s.substring(i, j); i = j; continue }
            val c = s[i]
            if ((c == 'i' || c == 'a') &&
                (i == 0 || !isAsciiWord(s[i - 1].code)) &&
                (i + 1 >= s.length || !isAsciiWord(s[i + 1].code))
            ) out += c.toString()
            i += Character.charCount(s.codePointAt(i))
        }
        return out
    }

    /** [lang] is (in) the language [code]: plain "zh" is both Chinese scripts. */
    fun langIs(lang: String, code: String) = lang == code || (lang == "zh" && code.startsWith("zh"))

    /** Two codes of one language for the purpose of "already in the target": both Chinese scripts count as one. */
    private fun sameFamily(a: String, b: String) = a == b || (a.startsWith("zh") && b.startsWith("zh"))

    /**
     * Whether a block is sent to the computer: never with nothing to
     * translate or source = target; with source "auto", a block not already
     * in the target; with a source, only a block in it.
     */
    fun shouldTranslate(block: String, source: String, target: String): Boolean {
        if (source != LiveLang.AUTO && source == target) return false
        val lang = detect(block)
        if (lang == NONE) return false
        if (source == LiveLang.AUTO) return !sameFamily(if (lang == "zh") "zh-Hans" else lang, target)
        return langIs(lang, source) && lang != target
    }
}
