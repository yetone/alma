// The inbox's own words (en, zh, ja, ko, vi). Words other pages have too (Later,
// Done, Open Chat) are looked up where they are drawn.

package me.yetone.alma.inbox

import me.yetone.alma.networking.InboxPR
import java.util.Locale
import me.yetone.alma.support.L10n

object InboxL {
    private val lang: Int get() = when {
        L10n.chinese -> 1
        L10n.choice == L10n.SYSTEM && Locale.getDefault().language == "ja" -> 2
        L10n.korean -> 3
        L10n.vietnamese -> 4
        else -> 0
    }
    private fun p(en: String, zh: String, ja: String, ko: String, vi: String = en) = when (lang) { 1 -> L10n.zh(zh); 2 -> ja; 3 -> ko; 4 -> vi; else -> en }

    val title get() = p("Inbox", "收件箱", "受信箱", "Inbox", "Hộp thư đến")

    // ---- The list ----
    val decide get() = p("Needs you", "等你决定", "あなたの判断待ち", "결정 필요", "Cần bạn")
    val review get() = p("To read", "等你看", "未読", "읽을 항목", "Để đọc")
    val older get() = p("Earlier", "更早", "以前", "이전", "Trước đó")
    val later get() = p("Later", "稍后", "あとで", "나중에", "Để sau")
    val empty get() = p("Congrats, you're all done", "恭喜，没有待办了", "すべて片付きました", "축하해요, 할 일이 없어요", "Chúc mừng, bạn đã xong hết")
    val tea get() = p("Time for a cup of tea", "可以轻松地喝杯茶了", "お茶でも飲んでひと息どうぞ", "느긋하게 차 한잔하세요", "Đến lúc uống một tách trà")
    val past get() = p("Read", "已读", "既読", "읽음", "Đã đọc")
    val putBack get() = p("Put Back in Inbox", "放回收件箱", "受信箱に戻す", "Inbox로 되돌리기", "Đưa lại vào hộp thư đến")
    /** On a row pulled aside, where there is no room for more. */
    val putBackShort get() = p("Put Back", "放回", "戻す", "되돌리기", "Đưa lại")
    val readAll get() = p("Mark All Read", "全部已读", "すべて既読にする", "모두 읽음으로 표시", "Đánh dấu tất cả đã đọc")
    val approval get() = p("Asks for permission", "请求你的许可", "許可を求めています", "권한을 요청했어요", "Đang xin phép")
    val question get() = p("Asks you something", "有问题要问你", "質問があります", "질문이 있어요", "Đang hỏi bạn điều gì đó")
    val failed get() = p("Stopped with an error", "出错停下了", "エラーで停止しました", "오류로 멈췄어요", "Đã dừng vì lỗi")
    val bot get() = p("Personal bot", "个人机器人", "パーソナルボット", "개인 봇", "Bot cá nhân")
    fun offline(computer: String) = p("$computer Offline", "$computer 离线", "$computer オフライン", "$computer 오프라인", "$computer ngoại tuyến").trim()

    // ---- The card ----
    val previous get() = p("Previous", "上一条", "前へ", "이전 항목", "Trước")
    val next get() = p("Next", "下一条", "次へ", "다음 항목", "Tiếp theo")
    val silent get() = p("It finished without saying anything.", "这一轮没有留下文字。", "何も書かずに終了しました。", "아무 말 없이 끝났어요.", "Nó đã kết thúc mà không nói gì.")
    val keepUnread get() = p("Keep Unread", "留作未读", "未読のままにする", "읽지 않음으로 유지", "Giữ chưa đọc")
    val dontAnswer get() = p("Don't Answer", "不回答", "回答しない", "답하지 않기", "Không trả lời")
    val send get() = p("Send", "发送", "送信", "보내기", "Gửi")
    val sendNext get() = p("Send, Then the Next", "发出，看下一条", "送信して次へ", "보내고 다음으로", "Gửi, rồi tiếp theo")
    val doneNext get() = p("Done, Then the Next", "看完了，下一条", "完了して次へ", "완료하고 다음으로", "Xong, rồi tiếp theo")
    val gone get() = p("No longer in the inbox", "已经不在收件箱里了", "受信箱にはもうありません", "더 이상 Inbox에 없어요", "Không còn trong hộp thư đến")
    fun unreachable(computer: String) = p(
        "$computer can't be reached. This is as it was last seen.",
        "连不上$computer，这是上次看到的样子。",
        "$computer に接続できません。最後に確認した時点の内容です。",
        "${computer}에 연결할 수 없어요. 마지막으로 확인한 내용이에요.",
        "Không kết nối được $computer. Đây là nội dung lần cuối nhìn thấy.",
    )
    val turnOver get() = p(
        "That turn is over. Your answer goes out as a new message.",
        "那一轮已经结束，你的回答会作为新消息发过去。",
        "そのターンは終了しました。回答は新しいメッセージとして送られます。",
        "해당 턴이 끝났어요. 답변은 새 메시지로 전송돼요.",
        "Lượt đó đã kết thúc. Câu trả lời của bạn sẽ gửi thành tin nhắn mới.",
    )
    val readOnly get() = p(
        "That turn is over, so this can no longer be answered.",
        "那一轮已经结束，不能再回答了。",
        "そのターンは終了したため、もう回答できません。",
        "해당 턴이 끝나서 더 이상 답할 수 없어요.",
        "Lượt đó đã kết thúc, nên không trả lời được nữa.",
    )
    val chatOnly get() = p(
        "This one can only be answered in its chat.",
        "这一条只能到原对话里回答。",
        "これは元のチャットでのみ回答できます。",
        "이 항목은 원래 채팅에서만 답할 수 있어요.",
        "Mục này chỉ trả lời được trong cuộc trò chuyện của nó.",
    )
    val nothingOpen get() = p("Nothing open", "没有打开的内容", "開いている項目はありません", "열린 항목 없음", "Chưa mở gì")

    // ---- What was just done ----
    fun read(title: String) = p("“$title” read", "「$title」已读", "「$title」を既読にしました", "“$title” 읽음", "Đã đọc “$title”")
    fun read(n: Int) = p("$n read", "$n 条已读", "$n 件を既読にしました", "${n}개 읽음", "Đã đọc $n")
    fun putAway(title: String) = p("“$title” put away", "「$title」已收起", "「$title」を片付けました", "“$title” 정리됨", "Đã cất “$title”")
    fun movedToLater(at: String) = p("Moved to Later · $at", "已移到稍后 · $at", "「あとで」に移動 · $at", "나중으로 옮겼어요 · $at", "Đã chuyển sang Để sau · $at")

    // ---- Board cards and pull requests ----
    val waitsCard get() = p("Waits for you to accept it", "等你验收", "あなたの承認待ちです", "승인을 기다려요", "Đang chờ bạn chấp nhận")
    val sendBackHint get() = p("Send back: what’s still missing?", "退回：还缺什么？", "差し戻し：まだ足りない点は？", "반려: 아직 부족한 점은?", "Gửi lại: còn thiếu gì?")
    fun openPR(n: Int) = p("Open PR #$n", "打开 PR #$n", "PR #$n を開く", "PR #$n 열기", "Mở PR #$n")
    fun need(n: InboxPR.Need) = when (n) {
        InboxPR.Need.Fail -> p("Checks failed", "CI 未通过", "チェック失敗", "검사 실패", "Kiểm tra thất bại")
        InboxPR.Need.Conflict -> p("Has conflicts", "有冲突", "競合あり", "충돌 있음", "Có xung đột")
        InboxPR.Need.Changes -> p("Changes requested", "要求修改", "変更依頼あり", "변경 요청됨", "Đã yêu cầu thay đổi")
        InboxPR.Need.Review -> p("Waits for review", "等待审查", "レビュー待ち", "검토 대기", "Đang chờ xem lại")
        InboxPR.Need.Merge -> p("Ready to merge", "可以合并", "マージ可能", "병합 가능", "Sẵn sàng hợp nhất")
    }

    // ---- Settings ----
    val unreadOpens get() = p("Tapping an Unread Message", "点未读消息时", "未読メッセージをタップ", "읽지 않은 메시지를 탭하면", "Khi chạm vào tin nhắn chưa đọc")
    val daily get() = p("Daily Inbox Reminder", "每日收件箱提醒", "受信箱の毎日のリマインダー", "매일 Inbox 알림", "Nhắc hộp thư đến hằng ngày")
    val opensChat get() = p("Opens the Chat", "打开对话", "チャットを開く", "채팅 열기", "Mở cuộc trò chuyện")
    val opensInbox get() = p("Shows It in the Inbox", "在收件箱里看", "受信箱で表示", "Inbox에서 보기", "Hiện trong hộp thư đến")
}
