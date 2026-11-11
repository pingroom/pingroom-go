package pingroom

// reservedLabelList is PingRoom's own notification buttons in their
// comparison form (see pingActionComparisonForm): every shipped translation of
// Pong back, Mute room, Confirm and the claim buttons, plus the bare words. A
// label equal to one of these, once folded, is refused. The list is sorted and
// equal to "reserved_labels" in testdata/contracts/ping-actions.json; the tests
// fail when the two differ. Combining marks are written as escapes.
var reservedLabelList = []string{
	"abbrechen", "abgeben", "ack", "acknowledge",
	"annuler", "annulla", "balasdenganpong", "batal",
	"benhallederim", "bestätigen", "bırak", "cancel",
	"cancelar", "cipensoio", "completato", "concluir",
	"concluído", "conferma", "confirm", "confirmar",
	"confirmer", "couperlesondusalon", "dejarlo", "devolverpong",
	"done", "erledigt", "euassumo", "eucuidodisso",
	"fatto", "fertig", "ichübernehme", "illtakeit",
	"i\u0307ptal", "jemenoccupe", "laisser", "lascia",
	"lepaskan", "letgo", "liberar", "listo",
	"meencargoyo", "meneoccupoio", "mute", "muteroom",
	"odayısessizeal", "onayla", "pingroom", "pong",
	"pongback", "ponggönder", "pongzurück", "pongभ\u0947ज\u0947\u0902",
	"pongを返す", "raumstummschalten", "renvoyerunpong", "respondercompong",
	"rispondiconpong", "sahkan", "sayaambil", "sayauruskan",
	"selesai", "senyapkanbilik", "silenciarsala", "silenziastanza",
	"soltar", "tamamla", "tamamlandı", "terminé",
	"unmute", "беру", "готово", "ответитьpong",
	"отказаться", "отключитьзвуккомнаты", "отмена", "отменить",
	"подтвердить", "явозьмусь", "أتخلىعنه", "إلغاء",
	"انجامشد", "بیصداکردناتاق", "تأكيد", "تأیید",
	"تخل\u064e\u0651عنه", "تم", "ردبـpong", "رهاکردن",
	"سأتولىالأمر", "كتمالغرفة", "لغو", "منانجامشمیدهم",
	"پاسخباpong", "छ\u094bड\u093cद\u0947\u0902", "छ\u094bड\u093c\u0947\u0902", "प\u0941ष\u094dट\u093fकर\u0947\u0902",
	"प\u0942र\u093eह\u0941आ", "म\u0948\u0902इस\u0947ल\u0947ल\u0942\u0901", "म\u0948\u0902स\u0902भ\u093eल\u0942\u0901ग\u093e", "रद\u094dदकर\u0947\u0902",
	"र\u0942मम\u094dय\u0942टकर\u0947\u0902", "キャンセル", "ルームをミュート", "取消",
	"回复pong", "完了", "完成", "将房间静音",
	"已完成", "引き受ける", "我來處理", "我来",
	"我来处理", "手放す", "放弃", "放棄",
	"确认", "確認",
}

var reservedPingActionLabels = func() map[string]bool {
	m := make(map[string]bool, len(reservedLabelList))
	for _, label := range reservedLabelList {
		m[label] = true
	}
	return m
}()

// ReservedPingActionLabels returns the labels no button may carry, in their comparison form.
func ReservedPingActionLabels() []string {
	return append([]string(nil), reservedLabelList...)
}
