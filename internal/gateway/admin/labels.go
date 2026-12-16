package admin

import (
	"html/template"
	"time"

	"google.golang.org/protobuf/types/known/timestamppb"

	corev1 "github.com/murattarslan-dev/tayfam-api/gen/tayfam/core/v1"
	identityv1 "github.com/murattarslan-dev/tayfam-api/gen/tayfam/identity/v1"
)

// panelZone is Turkey's time (UTC+3 all year since 2016). Times are UTC
// everywhere else; only the panel's display uses it.
func panelZone() *time.Location { return time.FixedZone("TSİ", 3*60*60) }

func templateFuncs() template.FuncMap {
	return template.FuncMap{
		"label":      label,
		"when":       when,
		"ts":         ts,
		"urgent":     urgent,
		"action":     actionLabel,
		"targetType": targetTypeLabel,
		"job":        jobLabel,
		"textField":  textFieldLabel,
		"htmx":       func() string { return HTMXPath },
		"activeMember": func(m *corev1.AdminMember) bool {
			return m.GetStatus() == corev1.MembershipStatus_MEMBERSHIP_STATUS_ACTIVE
		},
	}
}

// when formats a time for the panel; the zero time is a dash.
func when(t time.Time) string {
	if t.IsZero() {
		return "—"
	}
	return t.In(panelZone()).Format("02.01.2006 15:04") + " TSİ"
}

// ts formats a protobuf timestamp; unset is a dash.
func ts(t *timestamppb.Timestamp) string {
	if t == nil {
		return "—"
	}
	return when(t.AsTime())
}

// label is the Turkish name of an enum value shown on the panel.
func label(v any) string {
	switch x := v.(type) {
	case corev1.CatalogStatus:
		switch x {
		case corev1.CatalogStatus_CATALOG_STATUS_ACTIVE:
			return "Aktif"
		case corev1.CatalogStatus_CATALOG_STATUS_RETIRED:
			return "Emekli"
		}
	case corev1.BadgeScope:
		switch x {
		case corev1.BadgeScope_BADGE_SCOPE_USER:
			return "Kişi"
		case corev1.BadgeScope_BADGE_SCOPE_TAYFA:
			return "Tayfa"
		}
	case corev1.BadgeRuleKind:
		switch x {
		case corev1.BadgeRuleKind_BADGE_RULE_KIND_THRESHOLD:
			return "Eşik"
		case corev1.BadgeRuleKind_BADGE_RULE_KIND_FIRST:
			return "İlk katılım"
		case corev1.BadgeRuleKind_BADGE_RULE_KIND_CHAMPION:
			return "Şampiyonluk"
		}
	case corev1.EventMode:
		switch x {
		case corev1.EventMode_EVENT_MODE_IN_PERSON:
			return "Yüz yüze"
		case corev1.EventMode_EVENT_MODE_ONLINE:
			return "Online"
		}
	case corev1.TayfaStatus:
		switch x {
		case corev1.TayfaStatus_TAYFA_STATUS_ACTIVE:
			return "Aktif"
		case corev1.TayfaStatus_TAYFA_STATUS_WARNED:
			return "Uyarıldı (hareketsiz)"
		case corev1.TayfaStatus_TAYFA_STATUS_ARCHIVED:
			return "Arşivlendi"
		}
	case corev1.Role:
		switch x {
		case corev1.Role_ROLE_MEMBER:
			return "Üye"
		case corev1.Role_ROLE_MODERATOR:
			return "Moderatör"
		case corev1.Role_ROLE_ADMIN:
			return "Yönetici"
		}
	case corev1.MembershipStatus:
		switch x {
		case corev1.MembershipStatus_MEMBERSHIP_STATUS_INVITED:
			return "Davet edildi"
		case corev1.MembershipStatus_MEMBERSHIP_STATUS_PENDING:
			return "Onay bekliyor"
		case corev1.MembershipStatus_MEMBERSHIP_STATUS_ACTIVE:
			return "Aktif"
		case corev1.MembershipStatus_MEMBERSHIP_STATUS_BANNED:
			return "Tayfadan yasaklı"
		}
	case corev1.BehaviorSignal:
		switch x {
		case corev1.BehaviorSignal_BEHAVIOR_SIGNAL_REPORTS:
			return "Çoklu şikâyet"
		case corev1.BehaviorSignal_BEHAVIOR_SIGNAL_GROWTH:
			return "Yeni hesaplarla hızlı büyüme"
		case corev1.BehaviorSignal_BEHAVIOR_SIGNAL_DEPARTURES:
			return "Toplu çıkış / yönetici engeli"
		case corev1.BehaviorSignal_BEHAVIOR_SIGNAL_DM_REQUESTS:
			return "Yabancılara toplu mesaj isteği"
		}
	case corev1.ReportTargetType:
		return targetLabel(x)
	case corev1.ReportReason:
		return reasonLabel(x)
	case corev1.ReportPriority:
		if x == corev1.ReportPriority_REPORT_PRIORITY_MINOR_INVOLVED {
			return "18 yaş altı taraf"
		}
		return "Normal"
	case corev1.PlatformDecision:
		switch x {
		case corev1.PlatformDecision_PLATFORM_DECISION_CONTENT_REMOVED:
			return "İçerik kaldırıldı"
		case corev1.PlatformDecision_PLATFORM_DECISION_WARNED:
			return "Uyarıldı"
		case corev1.PlatformDecision_PLATFORM_DECISION_TAYFA_SUSPENDED:
			return "Tayfa askıya alındı"
		case corev1.PlatformDecision_PLATFORM_DECISION_USER_BANNED:
			return "Kullanıcı banlandı"
		case corev1.PlatformDecision_PLATFORM_DECISION_DISMISSED:
			return "Reddedildi"
		}
	case corev1.DiscoverReviewStatus:
		switch x {
		case corev1.DiscoverReviewStatus_DISCOVER_REVIEW_STATUS_PENDING:
			return "Başvuru bekliyor"
		case corev1.DiscoverReviewStatus_DISCOVER_REVIEW_STATUS_APPROVED:
			return "Onaylandı"
		case corev1.DiscoverReviewStatus_DISCOVER_REVIEW_STATUS_REJECTED:
			return "Reddedildi"
		case corev1.DiscoverReviewStatus_DISCOVER_REVIEW_STATUS_DROPPED:
			return "Otomatik düşürüldü"
		}
	case corev1.DiscoverDropReason:
		switch x {
		case corev1.DiscoverDropReason_DISCOVER_DROP_REASON_MEMBER_REPORT:
			return "Keşfet üyesinden şikâyet"
		case corev1.DiscoverDropReason_DISCOVER_DROP_REASON_NEGATIVE_FEEDBACK:
			return "Ciddi olumsuz geri bildirim"
		case corev1.DiscoverDropReason_DISCOVER_DROP_REASON_MEMBER_REMOVED:
			return "Keşfet üyesi çıkarıldı"
		}
	case identityv1.SanctionType:
		switch x {
		case identityv1.SanctionType_SANCTION_TYPE_SUSPEND:
			return "Askıda"
		case identityv1.SanctionType_SANCTION_TYPE_BAN:
			return "Banlı"
		}
	case corev1.ModerationMatch:
		switch x {
		case corev1.ModerationMatch_MODERATION_MATCH_WORD:
			return "Tam kelime"
		case corev1.ModerationMatch_MODERATION_MATCH_CONTAINS:
			return "İçinde geçen"
		}
	case corev1.ModerationCategory:
		switch x {
		case corev1.ModerationCategory_MODERATION_CATEGORY_GAMBLING:
			return "Kumar/bahis"
		case corev1.ModerationCategory_MODERATION_CATEGORY_DRUGS:
			return "Uyuşturucu"
		case corev1.ModerationCategory_MODERATION_CATEGORY_SEXUAL:
			return "Cinsel amaçlı buluşma/fuhuş"
		case corev1.ModerationCategory_MODERATION_CATEGORY_WEAPONS:
			return "Silah"
		case corev1.ModerationCategory_MODERATION_CATEGORY_OTHER:
			return "Diğer"
		}
	case corev1.ModerationTargetType:
		switch x {
		case corev1.ModerationTargetType_MODERATION_TARGET_TYPE_TAYFA:
			return "Tayfa"
		case corev1.ModerationTargetType_MODERATION_TARGET_TYPE_EVENT:
			return "Etkinlik"
		case corev1.ModerationTargetType_MODERATION_TARGET_TYPE_QUESTION:
			return "Soru"
		case corev1.ModerationTargetType_MODERATION_TARGET_TYPE_ANSWER:
			return "Cevap"
		case corev1.ModerationTargetType_MODERATION_TARGET_TYPE_LIBRARY_ITEM:
			return "Kütüphane kalemi"
		case corev1.ModerationTargetType_MODERATION_TARGET_TYPE_MATERIAL:
			return "Materyal"
		case corev1.ModerationTargetType_MODERATION_TARGET_TYPE_GARAGE_VEHICLE:
			return "Garaj aracı"
		case corev1.ModerationTargetType_MODERATION_TARGET_TYPE_EVENT_GUEST:
			return "Misafir takma adı"
		case corev1.ModerationTargetType_MODERATION_TARGET_TYPE_EVENT_VOTE_OPTION:
			return "Oylama seçeneği"
		case corev1.ModerationTargetType_MODERATION_TARGET_TYPE_EVENT_QUESTION:
			return "Etkinlik sorusu"
		case corev1.ModerationTargetType_MODERATION_TARGET_TYPE_DAILY_ITEM:
			return "Günlük"
		case corev1.ModerationTargetType_MODERATION_TARGET_TYPE_HOME_COUNTDOWN:
			return "Ana sayfa geri sayımı"
		case corev1.ModerationTargetType_MODERATION_TARGET_TYPE_POLL:
			return "Anket seçenekleri"
		case corev1.ModerationTargetType_MODERATION_TARGET_TYPE_TAG:
			return "Soru-Cevap etiketi"
		}
	case corev1.LegalHoldTarget:
		return legalHoldTargetLabel(x)
	case corev1.LegalHoldCategory:
		switch x {
		case corev1.LegalHoldCategory_LEGAL_HOLD_CATEGORY_CHILD_SAFETY:
			return "Çocuk/genç güvenliği"
		case corev1.LegalHoldCategory_LEGAL_HOLD_CATEGORY_VIOLENCE:
			return "Gerçek şiddet tehdidi"
		case corev1.LegalHoldCategory_LEGAL_HOLD_CATEGORY_CRIME:
			return "Açık suç şüphesi"
		case corev1.LegalHoldCategory_LEGAL_HOLD_CATEGORY_AUTHORITY_REQUEST:
			return "Yetkili makam talebi"
		case corev1.LegalHoldCategory_LEGAL_HOLD_CATEGORY_OTHER:
			return "Diğer"
		}
	case corev1.LegalHoldSource:
		switch x {
		case corev1.LegalHoldSource_LEGAL_HOLD_SOURCE_REPORT:
			return "Şikâyetle kendiliğinden"
		case corev1.LegalHoldSource_LEGAL_HOLD_SOURCE_PANEL:
			return "Panelden"
		}
	case corev1.LegalHoldEnd:
		switch x {
		case corev1.LegalHoldEnd_LEGAL_HOLD_END_RELEASED:
			return "Kaldırıldı"
		case corev1.LegalHoldEnd_LEGAL_HOLD_END_EXPIRED:
			return "Süresi doldu"
		}
	case corev1.LegalNoticeKind:
		switch x {
		case corev1.LegalNoticeKind_LEGAL_NOTICE_KIND_REPORT:
			return "Bildirim yapıldı"
		case corev1.LegalNoticeKind_LEGAL_NOTICE_KIND_REQUEST:
			return "Resmi talep geldi"
		case corev1.LegalNoticeKind_LEGAL_NOTICE_KIND_DELIVERY:
			return "Veri teslim edildi"
		}
	case corev1.LegalAuthority:
		switch x {
		case corev1.LegalAuthority_LEGAL_AUTHORITY_EMERGENCY:
			return "112"
		case corev1.LegalAuthority_LEGAL_AUTHORITY_BTK:
			return "BTK (İhbar Web / Alo 141)"
		case corev1.LegalAuthority_LEGAL_AUTHORITY_PROSECUTOR:
			return "Cumhuriyet Başsavcılığı"
		case corev1.LegalAuthority_LEGAL_AUTHORITY_POLICE:
			return "Emniyet"
		case corev1.LegalAuthority_LEGAL_AUTHORITY_GENDARMERIE:
			return "Jandarma"
		case corev1.LegalAuthority_LEGAL_AUTHORITY_COURT:
			return "Mahkeme"
		case corev1.LegalAuthority_LEGAL_AUTHORITY_OTHER:
			return "Diğer kurum"
		}
	}
	return "—"
}

func legalHoldTargetLabel(t corev1.LegalHoldTarget) string {
	switch t {
	case corev1.LegalHoldTarget_LEGAL_HOLD_TARGET_TAYFA:
		return "Tayfa (tamamı)"
	case corev1.LegalHoldTarget_LEGAL_HOLD_TARGET_REPORT:
		return "Şikâyet kaydı"
	case corev1.LegalHoldTarget_LEGAL_HOLD_TARGET_ANNOUNCEMENT:
		return "Duyuru"
	case corev1.LegalHoldTarget_LEGAL_HOLD_TARGET_EVENT:
		return "Etkinlik"
	case corev1.LegalHoldTarget_LEGAL_HOLD_TARGET_QUESTION:
		return "Soru"
	case corev1.LegalHoldTarget_LEGAL_HOLD_TARGET_ANSWER:
		return "Cevap"
	case corev1.LegalHoldTarget_LEGAL_HOLD_TARGET_POLL:
		return "Anket"
	case corev1.LegalHoldTarget_LEGAL_HOLD_TARGET_LOG_ENTRY:
		return "Günlük kaydı"
	case corev1.LegalHoldTarget_LEGAL_HOLD_TARGET_EVENT_PHOTO:
		return "Albüm fotoğrafı"
	case corev1.LegalHoldTarget_LEGAL_HOLD_TARGET_EVENT_QUESTION:
		return "Etkinlik sorusu"
	case corev1.LegalHoldTarget_LEGAL_HOLD_TARGET_DAILY_ITEM:
		return "Günün içeriği"
	case corev1.LegalHoldTarget_LEGAL_HOLD_TARGET_LIBRARY_ITEM:
		return "Kütüphane kalemi"
	case corev1.LegalHoldTarget_LEGAL_HOLD_TARGET_MATERIAL:
		return "Materyal"
	case corev1.LegalHoldTarget_LEGAL_HOLD_TARGET_GARAGE_VEHICLE:
		return "Garaj aracı"
	}
	return "—"
}

// textFieldLabel is the Turkish name of a flagged text's field
// (ModerationText.field).
func textFieldLabel(field string) string {
	switch field {
	case "name":
		return "Ad"
	case "description":
		return "Açıklama"
	case "title":
		return "Başlık"
	case "body":
		return "Metin"
	case "note":
		return "Not"
	case "url":
		return "Bağlantı"
	case "make":
		return "Marka"
	case "model":
		return "Model"
	case "color":
		return "Renk"
	case "nickname":
		return "Takma ad"
	case "label":
		return "Seçenek"
	case "attribution":
		return "Kaynak"
	case "option":
		return "Seçenek"
	}
	return field
}

func targetLabel(t corev1.ReportTargetType) string {
	switch t {
	case corev1.ReportTargetType_REPORT_TARGET_TYPE_USER:
		return "Kullanıcı"
	case corev1.ReportTargetType_REPORT_TARGET_TYPE_TAYFA:
		return "Tayfa"
	case corev1.ReportTargetType_REPORT_TARGET_TYPE_ANNOUNCEMENT:
		return "Duyuru"
	case corev1.ReportTargetType_REPORT_TARGET_TYPE_EVENT:
		return "Etkinlik"
	case corev1.ReportTargetType_REPORT_TARGET_TYPE_QUESTION:
		return "Soru"
	case corev1.ReportTargetType_REPORT_TARGET_TYPE_ANSWER:
		return "Cevap"
	case corev1.ReportTargetType_REPORT_TARGET_TYPE_POLL:
		return "Anket"
	case corev1.ReportTargetType_REPORT_TARGET_TYPE_FISHING_CATCH:
		return "Günlük kaydı"
	case corev1.ReportTargetType_REPORT_TARGET_TYPE_EVENT_PHOTO:
		return "Albüm fotoğrafı"
	case corev1.ReportTargetType_REPORT_TARGET_TYPE_DM_MESSAGE:
		return "Birebir mesaj"
	case corev1.ReportTargetType_REPORT_TARGET_TYPE_CHANNEL_MESSAGE:
		return "Kanal mesajı"
	case corev1.ReportTargetType_REPORT_TARGET_TYPE_EVENT_QUESTION:
		return "Etkinlik sorusu"
	case corev1.ReportTargetType_REPORT_TARGET_TYPE_DAILY_ITEM:
		return "Günün içeriği"
	case corev1.ReportTargetType_REPORT_TARGET_TYPE_LIBRARY_ITEM:
		return "Kütüphane kalemi"
	case corev1.ReportTargetType_REPORT_TARGET_TYPE_MATERIAL:
		return "Materyal"
	case corev1.ReportTargetType_REPORT_TARGET_TYPE_GARAGE_VEHICLE:
		return "Garaj aracı"
	}
	return "—"
}

func reasonLabel(r corev1.ReportReason) string {
	switch r {
	case corev1.ReportReason_REPORT_REASON_HARASSMENT:
		return "Taciz"
	case corev1.ReportReason_REPORT_REASON_HATE_SPEECH:
		return "Nefret söylemi"
	case corev1.ReportReason_REPORT_REASON_VIOLENCE:
		return "Şiddet veya tehdit"
	case corev1.ReportReason_REPORT_REASON_PRIVACY:
		return "Kişisel bilgi paylaşımı"
	case corev1.ReportReason_REPORT_REASON_IMPERSONATION:
		return "Kimliğe bürünme"
	case corev1.ReportReason_REPORT_REASON_ILLEGAL_TRADE:
		return "Yasa dışı ticaret"
	case corev1.ReportReason_REPORT_REASON_DRUGS:
		return "Uyuşturucu"
	case corev1.ReportReason_REPORT_REASON_GAMBLING:
		return "Kumar"
	case corev1.ReportReason_REPORT_REASON_DANGEROUS_ACTIVITY:
		return "Tehlikeli etkinlik"
	case corev1.ReportReason_REPORT_REASON_FAKE_EVENT:
		return "Sahte etkinlik"
	case corev1.ReportReason_REPORT_REASON_SEXUAL_CONTENT:
		return "Cinsel içerik"
	case corev1.ReportReason_REPORT_REASON_CHILD_SAFETY:
		return "Çocuk/genç güvenliği"
	case corev1.ReportReason_REPORT_REASON_SPAM:
		return "Spam"
	case corev1.ReportReason_REPORT_REASON_COPYRIGHT:
		return "Telif hakkı"
	case corev1.ReportReason_REPORT_REASON_STAFF_CONDUCT:
		return "Yönetici/moderatör davranışı"
	case corev1.ReportReason_REPORT_REASON_OTHER:
		return "Diğer"
	case corev1.ReportReason_REPORT_REASON_PAID_TUTORING:
		return "Ücretli özel ders"
	}
	return "—"
}
