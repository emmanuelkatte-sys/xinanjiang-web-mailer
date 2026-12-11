// Code generated from anti-decompile evidence (MX解析::.cctor CIL). DO NOT EDIT MANUALLY.
//
// 原版 Services.MX解析 在真正查 DNS 之前有两层本地知识：
//  1. _内置：146 条域名 → MX 主机（覆盖日本运营商、国内邮局、主流邮箱）
//  2. _后缀规则：4 条后缀 → MX 主机（.ocn.ne.jp / .biglobe.ne.jp / .eonet.ne.jp / .plala.or.jp）
//
// 命中即直接返回，不查 DNS；未命中才走 DNS 并按 Preference 排序，结果进缓存。
package deliver

// builtinMX 是原版内置的域名 → MX 主机映射（顺序即优先级）。
var builtinMX = map[string][]string{
	"126.com": {
		"126mx00.mxmail.netease.com", "126mx01.mxmail.netease.com", "126mx02.mxmail.netease.com",
	},
	"163.com": {
		"163mx00.mxmail.netease.com", "163mx01.mxmail.netease.com", "163mx02.mxmail.netease.com",
	},
	"ac.auone-net.jp": {
		"mx03.auone-net.jp",
	},
	"aikis.or.jp": {
		"mx.aikis.or.jp",
	},
	"aitai.ne.jp": {
		"apex1.aitai.ne.jp", "apex2.aitai.ne.jp",
	},
	"alpha-net.ne.jp": {
		"aaa0.mx.cloud-mail.jp",
	},
	"alto.ne.jp": {
		"misaki.alto.ne.jp",
	},
	"aol.com": {
		"mx-aol.mail.gm0.yahoodns.net",
	},
	"asahi-net.or.jp": {
		"asahinet-mx-v4.xspmail.jp", "asahinet-mx-v6.xspmail.jp",
	},
	"au.com": {
		"mx11.au.com", "mx12.au.com", "mx13.au.com",
		"mx14.au.com", "mx21.au.com", "mx22.au.com",
		"mx23.au.com", "mx24.au.com",
	},
	"auone-net.jp": {
		"fa1217.secure.jp",
	},
	"avis.ne.jp": {
		"nag.avis.ne.jp",
	},
	"bbiq.jp": {
		"qt-mx.xspmail.jp",
	},
	"big.or.jp": {
		"mx.sweep-on.net", "mx01.sweep-on.net", "mx02.sweep-on.net",
		"mx03.sweep-on.net", "mx04.sweep-on.net",
	},
	"biglobe.ne.jp": {
		"bgmgate1.biglobe.ne.jp", "bgmgate2.biglobe.ne.jp", "bgmgate9.biglobe.ne.jp",
	},
	"canvas.ne.jp": {
		"ex.canvas.ne.jp",
	},
	"catv296.ne.jp": {
		"mx.catv296.ne.jp",
	},
	"ccnw.ne.jp": {
		"hmx.cnci.jp",
	},
	"ceres.ne.jp": {
		"smtp.ceres.ne.jp",
	},
	"chukai.ne.jp": {
		"smartsrv1.cynet.co.jp", "smartsrv2.cynet.co.jp", "antivirus5.cynet.co.jp",
	},
	"cnc.ne.jp": {
		"mgf.cybermail.jp",
	},
	"cnci.jp": {
		"hmx.cnci.jp",
	},
	"cnet.ne.jp": {
		"po.cnet.ne.jp",
	},
	"cnh.ne.jp": {
		"vps12.coralnet.or.jp",
	},
	"commufa.jp": {
		"opmail.commufa.jp",
	},
	"coralnet.or.jp": {
		"mail-a.coralnet.or.jp",
	},
	"ctb.ne.jp": {
		"aspmx.ctb.ne.jp",
	},
	"cty-net.ne.jp": {
		"cty-mx-v4.xspmail.jp", "cty-mx-v6.xspmail.jp",
	},
	"cyberhome.ne.jp": {
		"c-ml.cyberhome.ne.jp",
	},
	"dcn.ne.jp": {
		"po.dcn.ne.jp",
	},
	"din.or.jp": {
		"mx.din.or.jp",
	},
	"dion.ne.jp": {
		"fa1217.secure.jp",
	},
	"disney.ne.jp": {
		"mx.disney.ne.jp",
	},
	"docomo.ne.jp": {
		"mfsmax.docomo.ne.jp",
	},
	"dti.ne.jp": {
		"mx.dti.ad.jp",
	},
	"emnet.ne.jp": {
		"mailmlb.emnet.ne.jp",
	},
	"enjoy.ne.jp": {
		"amx.enjoy.ne.jp",
	},
	"eonet.ne.jp": {
		"mx1.eonet.ne.jp",
	},
	"excite.co.jp": {
		"mx.mose-mail.jp",
	},
	"ezweb.ne.jp": {
		"mx11.au.com", "mx12.au.com", "mx13.au.com",
		"mx14.au.com", "mx21.au.com", "mx22.au.com",
		"mx23.au.com", "mx24.au.com",
	},
	"future.ne.jp": {
		"future.ne.jp",
	},
	"gctv.ne.jp": {
		"cnci-mx-v4.xspmail.jp",
	},
	"gmail.com": {
		"gmail-smtp-in.l.google.com", "alt1.gmail-smtp-in.l.google.com", "alt2.gmail-smtp-in.l.google.com",
		"alt3.gmail-smtp-in.l.google.com", "alt4.gmail-smtp-in.l.google.com",
	},
	"gmobb.jp": {
		"mx.gmo.jp",
	},
	"gmx.com": {
		"mx00.gmx.net", "mx01.gmx.net",
	},
	"gol.com": {
		"mx.mail.gol.com", "mx2.mail.gol.com",
	},
	"googlemail.com": {
		"gmail-smtp-in.l.google.com", "alt1.gmail-smtp-in.l.google.com", "alt2.gmail-smtp-in.l.google.com",
	},
	"harenet.ne.jp": {
		"po.harenet.ne.jp",
	},
	"hi-ho.ne.jp": {
		"mx.mose-mail.jp",
	},
	"hotmail.co.jp": {
		"apc.olc.protection.outlook.com",
	},
	"hotmail.com": {
		"hotmail-com.olc.protection.outlook.com",
	},
	"i.softbank.jp": {
		"msv.softbank.jp",
	},
	"ic-net.or.jp": {
		"mxi01.ic-net.or.jp", "mxi02.ic-net.or.jp",
	},
	"icloud.com": {
		"mx01.mail.icloud.com", "mx02.mail.icloud.com",
	},
	"ictv.ne.jp": {
		"smartsrv1.cynet.co.jp", "smartsrv2.cynet.co.jp", "antivirus5.cynet.co.jp",
	},
	"icv.ne.jp": {
		"mgw1.mx.zaq.ne.jp", "mgw2.mx.zaq.ne.jp",
	},
	"iij4u.or.jp": {
		"omgi.iij.ad.jp",
	},
	"infoweb.ne.jp": {
		"smmx.nifty.com",
	},
	"interlink.or.jp": {
		"mx.interlink.or.jp",
	},
	"interq.or.jp": {
		"cmx.gmo.jp", "mx.members.interq.or.jp",
	},
	"itscom.jp": {
		"itscom-jp.mail.protection.outlook.com",
	},
	"itscom.net": {
		"smtp99.itscom.net",
	},
	"iwafune.ne.jp": {
		"mx2.ncom.ad.jp", "mx3.ncom.ad.jp",
	},
	"janis.or.jp": {
		"cng0.mx.cloud-mail.jp", "cng0.mx2.cloud-mail.jp",
	},
	"jcom.home.ne.jp": {
		"mgw1.mx.zaq.ne.jp", "mgw2.mx.zaq.ne.jp",
	},
	"jcom.zaq.ne.jp": {
		"mgw1.mx.zaq.ne.jp", "mgw2.mx.zaq.ne.jp",
	},
	"jp-c.ne.jp": {
		"msv.softbank.ne.jp",
	},
	"jp-d.ne.jp": {
		"msv.softbank.ne.jp",
	},
	"jp-h.ne.jp": {
		"msv.softbank.ne.jp",
	},
	"jp-k.ne.jp": {
		"msv.softbank.ne.jp",
	},
	"jp-n.ne.jp": {
		"msv.softbank.ne.jp",
	},
	"jp-r.ne.jp": {
		"msv.softbank.ne.jp",
	},
	"jp-s.ne.jp": {
		"msv.softbank.ne.jp",
	},
	"jp-t.ne.jp": {
		"msv.softbank.ne.jp",
	},
	"kamome.or.jp": {
		"mail.kamome.or.jp",
	},
	"katch.ne.jp": {
		"cnci-mx-v4.xspmail.jp",
	},
	"kcn.jp": {
		"mailgw.kcn.ne.jp",
	},
	"kcn.ne.jp": {
		"mailgw.kcn.ne.jp",
	},
	"kcv.ne.jp": {
		"mx.kcv.ne.jp",
	},
	"live.com": {
		"live-com.olc.protection.outlook.com",
	},
	"live.jp": {
		"apc.olc.protection.outlook.com",
	},
	"mac.com": {
		"mx01.mail.icloud.com", "mx02.mail.icloud.com",
	},
	"mahoroba.ne.jp": {
		"ns0.mahoroba.ne.jp",
	},
	"mail.com": {
		"mx00.mail.com", "mx01.mail.com",
	},
	"marimo.or.jp": {
		"rabbit-red-133a94b04efb237c.znlc.jp",
	},
	"mbox.ne.jp": {
		"gtx703.robotechs.net",
	},
	"me.com": {
		"mx01.mail.icloud.com", "mx02.mail.icloud.com",
	},
	"mediacat.ne.jp": {
		"cnci-mx-v4.xspmail.jp",
	},
	"mesh.ne.jp": {
		"mailx10.mesh.ad.jp",
	},
	"mfnet.ne.jp": {
		"sv.mfnet.ne.jp",
	},
	"mics.ne.jp": {
		"mx.mics.ne.jp",
	},
	"mineo.jp": {
		"kopt-mx.xspmail.jp",
	},
	"mint.or.jp": {
		"mfl2.mint.or.jp",
	},
	"mnet.ne.jp": {
		"mx.mnet.ne.jp",
	},
	"mopera.net": {
		"exmta.mopera.net",
	},
	"msn.com": {
		"msn-com.olc.protection.outlook.com",
	},
	"ncn.ne.jp": {
		"mail.ncn.ne.jp",
	},
	"ncv.ne.jp": {
		"mx.ncv.ne.jp",
	},
	"nifty.com": {
		"mx2.nifty.com",
	},
	"nsknet.or.jp": {
		"cns0.mx.cloud-mail.jp",
	},
	"nuro.jp": {
		"mx1.nuro.jp", "mx2.nuro.jp",
	},
	"ocn.ne.jp": {
		"mw2prrw31p.bizmw.com",
	},
	"odn.ne.jp": {
		"sbkk.in.tmems-jp.trendmicro.com",
	},
	"outlook.com": {
		"outlook-com.olc.protection.outlook.com",
	},
	"outlook.jp": {
		"apc.olc.protection.outlook.com",
	},
	"p1.coralnet.or.jp": {
		"mxo.coralnet.or.jp",
	},
	"pdx.ne.jp": {
		"ymx1.softbank.ne.jp",
	},
	"plala.or.jp": {
		"mmx.plala.or.jp", "v6mmx.plala.or.jp",
	},
	"point.ne.jp": {
		"mx.dti.ad.jp",
	},
	"poporo.ne.jp": {
		"mail2.poporo.ne.jp",
	},
	"protonmail.com": {
		"mail.protonmail.ch", "mailsec.protonmail.ch",
	},
	"qq.com": {
		"mx1.qq.com", "mx2.qq.com", "mx3.qq.com",
	},
	"rakuten.jp": {
		"mx.mail.gol.com", "mx2.mail.gol.com",
	},
	"sannet.ne.jp": {
		"mx.mail.gol.com", "mx2.mail.gol.com",
	},
	"so-net.ne.jp": {
		"ms-ext91.so-net.ne.jp",
	},
	"softbank.ne.jp": {
		"msv.softbank.ne.jp",
	},
	"spacelan.ne.jp": {
		"cns1.mx.cloud-mail.jp",
	},
	"starcat.ne.jp": {
		"catv02.starcat.ne.jp",
	},
	"stnet.ne.jp": {
		"ma.stnet.ad.jp",
	},
	"sun-inet.or.jp": {
		"mx003.sun-inet.or.jp", "mx004.sun-inet.or.jp",
	},
	"sunfield.ne.jp": {
		"s-field14.sunfield.ne.jp", "s-field15.sunfield.ne.jp", "s-field16.sunfield.ne.jp",
		"s-field17.sunfield.ne.jp",
	},
	"tcp-ip.or.jp": {
		"atom3.tcp-net.ad.jp",
	},
	"tees.ne.jp": {
		"fmail.tees.ne.jp",
	},
	"thn.ne.jp": {
		"mx.basmail.jp", "mx6.basmail.jp",
	},
	"tiki.ne.jp": {
		"mailex.tiki.ne.jp",
	},
	"tnc.ne.jp": {
		"mailgw3.oneoffice.jp",
	},
	"tokai.or.jp": {
		"mx.basmail.jp", "mx6.basmail.jp",
	},
	"topia.ne.jp": {
		"topiatoppy.sakura.ne.jp",
	},
	"tp1.jp": {
		"hbj0.mx.cloud-mail.jp", "hbj0.mx2.cloud-mail.jp",
	},
	"ttcn.ne.jp": {
		"mx.dti.ad.jp",
	},
	"ttv.ne.jp": {
		"ckk5.mx.cloud-mail.jp", "ckk5.mx2.cloud-mail.jp",
	},
	"tvt.ne.jp": {
		"mx.tvt.ne.jp",
	},
	"uqmobile.jp": {
		"mx01.au.com", "mx02.au.com",
	},
	"vc-net.ne.jp": {
		"mx.vc-net.ne.jp",
	},
	"wakwak.com": {
		"www.nw.wakwak.com", "mail1.wakwak.com",
	},
	"willcom.com": {
		"ymx1.softbank.ne.jp",
	},
	"wind.ne.jp": {
		"mail.wind.ne.jp",
	},
	"wm.pdx.ne.jp": {
		"ymx1.softbank.ne.jp",
	},
	"yahoo.co.jp": {
		"mx1.mail.yahoo.co.jp", "mx2.mail.yahoo.co.jp", "mx3.mail.yahoo.co.jp",
		"mx5.mail.yahoo.co.jp",
	},
	"yahoo.com": {
		"mta5.am0.yahoodns.net", "mta6.am0.yahoodns.net", "mta7.am0.yahoodns.net",
	},
	"ybb.ne.jp": {
		"ybbmx1.mail.yahoo.co.jp",
	},
	"yin.or.jp": {
		"mx.yin.or.jp",
	},
	"ymail.ne.jp": {
		"zmx1.mail.yahoo.co.jp",
	},
	"ymobile.ne.jp": {
		"mail1.ymobile.softbank.ne.jp",
	},
	"zaq.ne.jp": {
		"mx.vip.virt.tmta.zaq.ad.jp",
	},
	"ztv.ne.jp": {
		"antispam.ztv.ne.jp",
	},
}

// mxSuffixRule 是后缀规则：域名以 Suffix 结尾时直接使用 Hosts。
type mxSuffixRule struct {
	Suffix string
	Hosts  []string
}

// mxSuffixRules 与原版 _后缀规则 一一对应。
var mxSuffixRules = []mxSuffixRule{
	{".ocn.ne.jp", []string{"ocn-fc-r-01.ocn.ad.jp"}},
	{".biglobe.ne.jp", []string{"bgmgate1.biglobe.ne.jp", "bgmgate2.biglobe.ne.jp", "bgmgate9.biglobe.ne.jp"}},
	{".eonet.ne.jp", []string{"kopt-mx.xspmail.jp"}},
	{".plala.or.jp", []string{"mx.plala.or.jp", "mbd2.plala.or.jp", "v6mx.plala.or.jp"}},
}

// 缓存有效期（原版 成功有效期 30s / 失败有效期 5s）。
const (
	mxCacheSuccessTTL = 30 * 1e9 // 30s
	mxCacheFailTTL    = 5 * 1e9  // 5s
)
