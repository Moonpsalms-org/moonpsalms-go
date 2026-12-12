package metadata

import (
	"html"
	"regexp"
	"strings"
	"unicode"
)

var (
	introBBCodePattern  = regexp.MustCompile(`(?i)\[/?(?:url|b|i|u|s|quote|spoiler|code|color|size|font|align|center|list|\*)(?:=[^\]]*)?\]`)
	introSourceNote     = regexp.MustCompile(`(?is)\s*\[from\s+[^\]]*\]\s*$`)
	introLineEscape     = regexp.MustCompile(`\\[ \t]*\n`)
	introParagraphBreak = regexp.MustCompile(`\n[ \t]*\n+`)
	ancillaryTitle      = regexp.MustCompile(`(?i)\b(?:original\s+soundtrack|soundtrack|ost|artbook|fanbook|drama\s*cd|vocal\s+(?:collection|album))\b`)
	aliasPunctuation    = strings.NewReplacer("’", "'", "‘", "'", "ʼ", "'", "～", "~", "〜", "~")
	romanNumerals       = strings.NewReplacer("Ⅰ", "I", "Ⅱ", "II", "Ⅲ", "III", "Ⅳ", "IV", "Ⅴ", "V", "Ⅵ", "VI", "Ⅶ", "VII", "Ⅷ", "VIII", "Ⅸ", "IX", "Ⅹ", "X", "Ⅺ", "XI", "Ⅻ", "XII")
)

// Simplified forms aid paragraph classification together with Han/kana counts.
const simplifiedChineseIndicators = "与两这们个为说对让给现样经爱书风无业买传优侦军农击创删剧办动华卖变叹吗听员响唤嘱团围图墙头夺奖妈孙审宽导尘层岁岛币师带帮庙归忆忧怀态恶恼惊愿戏战护报拟择挥摄显术权极标树梦检汉泪泽测济浓润渐渗满狮猎环电疗疯盘监离积稳穷窃简类粮红纤纪纱纵纷纸纽线细终绍络绝统绣继绩续绮绳维绿缠缩罗罚职联肤肾脏脑脸艺节苏苹茧荐荆获药莲萝营蓝蕴虑虏虾补袭见观视览认训议记讲许论设证评识诉词译诗话询该语误请读课谁调谈谢谨负责贤财质贩购贵费资赏赔赛赞达远违连迟选遗邻释鉴针钞钟钢钱钻铁铜铝银铸铺链销锁锋错锦键镇镜门闪闭问闯闲间闻阅阔队阳阴阵阶际陆陈险隐难顶项顾领颈题颜颤飞饮饰饱饼饿馆马驭驰驱驶骂验骗骚骤鱼鸟鸡鸣鹅齐齿龙龟"

func cleanIntro(raw string) string {
	value := html.UnescapeString(raw)
	value = strings.NewReplacer("\r\n", "\n", "\r", "\n", "\u00a0", " ").Replace(value)
	value = introLineEscape.ReplaceAllString(value, "\n")
	value = strings.NewReplacer(`\[`, "[", `\]`, "]", `\~`, "~").Replace(value)
	value = strings.TrimSuffix(strings.TrimSpace(value), `\`)
	value = introBBCodePattern.ReplaceAllString(value, "")
	value = introSourceNote.ReplaceAllString(value, "")
	return cleanText(value)
}

func aliasKey(value string) string {
	return strings.ToLower(aliasPunctuation.Replace(cleanText(value)))
}

// Classify complete paragraphs so Han-only Chinese sentences stay with their context.
func splitJapaneseIntro(value string) (string, string) {
	var japanese, chinese []string
	for _, paragraph := range introParagraphBreak.Split(value, -1) {
		hasKana := false
		han, simplified, particles := 0, 0, 0
		for _, r := range paragraph {
			if unicode.In(r, unicode.Hiragana, unicode.Katakana) {
				hasKana = true
			}
			if unicode.In(r, unicode.Han) {
				han++
			}
			if strings.ContainsRune(simplifiedChineseIndicators, r) {
				simplified++
			}
			if strings.ContainsRune("的了是在与", r) {
				particles++
			}
		}
		if !hasKana && han >= 15 && (simplified >= 2 || particles >= 3) {
			chinese = append(chinese, paragraph)
		} else {
			japanese = append(japanese, paragraph)
		}
	}
	return cleanText(strings.Join(japanese, "\n\n")), cleanText(strings.Join(chinese, "\n\n"))
}
