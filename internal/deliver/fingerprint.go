package deliver

import (
	"fmt"
	"math/rand"
	"time"
)

// RandomXMailer 返回一个随机的客户端标识，对应原版 SMTP服务.生成XMailer。
//
// 原版在未禁用 X-Mailer 时会写入随机值；禁用由头位图 bit0 控制。
var xmailerPool = []string{
	"Microsoft Outlook 16.0",
	"Microsoft Outlook 15.0",
	"Microsoft Outlook 14.0",
	"Apple Mail (2.3654.120.0.1.13)",
	"Apple Mail (2.3696.120.41.1.11)",
	"Mozilla Thunderbird 115.4.1",
	"Mozilla Thunderbird 102.15.0",
	"Mailbird/2.9.86",
	"eM Client 9.2.2093",
	"Foxmail 7.2.23.116",
	"Windows Mail",
	"Mail (Windows 10)",
	"YahooMailProxy",
	"Evolution 3.44.4",
	"KMail 5.22.3",
	"Zoho Mail Desktop",
}

// RandomXMailer 随机挑一个客户端标识。
func RandomXMailer() string {
	return xmailerPool[rand.Intn(len(xmailerPool))]
}

// JitteredDate 对发信时间做抖动，对应原版 SecurityAnalyzerHelper.GetJitteredDate。
//
// 原版目的：避免整批邮件落在同一秒，形成「时间戳聚类」特征。
// 抖动范围：向过去 0~180 分钟，秒级随机。
func JitteredDate(base time.Time) time.Time {
	if base.IsZero() {
		base = time.Now()
	}
	const maxShiftMinutes = 180
	mins := rand.Intn(maxShiftMinutes + 1)
	secs := rand.Intn(60)
	return base.Add(-time.Duration(mins)*time.Minute - time.Duration(secs)*time.Second)
}

// jitteredDateString 便于日志与变量展示。
func jitteredDateString(t time.Time) string {
	return t.Format(time.RFC1123Z)
}

var _ = fmt.Sprintf
