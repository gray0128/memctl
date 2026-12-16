package vault_test

import (
	"strings"
	"testing"

	"github.com/gray0128/memctl/internal/memerr"
	"github.com/gray0128/memctl/internal/vault"
)

func TestCheckRelativeTimeRejectsCNAndENDeictics(t *testing.T) {
	cnCases := []string{
		"昨天修复了同步冲突",
		"前天切换了配置",
		"今天上线了新版本",
		"明天迁移数据库",
		"后天清理过期分支",
		"上周重构了索引模块",
		"本周启用了本地缓存",
		"这周调整了重试间隔",
		"下周下线旧接口",
		"上个月升级了依赖",
		"上月完成了压测",
		"本月冻结 schema 变更",
		"下个月归档旧日志",
		"下月切换新域名",
		"近期频繁出现超时",
		"最近偶发连接重置",
		"刚才重启了构建机",
		"刚刚更新了白名单",
		"前几天排查过内存泄漏",
		"几天前关闭了远端任务",
	}
	for _, fact := range cnCases {
		err := vault.CheckRelativeTime(fact, "")
		if err == nil {
			t.Fatalf("CheckRelativeTime(%q, \"\") = nil, want INVALID_ARGUMENT", fact)
		}
		ce, ok := memerr.As(err)
		if !ok || ce.Code != memerr.InvalidArgument {
			t.Fatalf("CheckRelativeTime(%q, \"\") error = %v, want INVALID_ARGUMENT", fact, err)
		}
		if !strings.Contains(ce.Message, "YYYY-MM-DD") || !strings.Contains(ce.Message, "--until") {
			t.Fatalf("error message %q missing guidance for YYYY-MM-DD and --until", ce.Message)
		}
	}

	enCases := []string{
		"Deployed hotfix yesterday",
		"Today we rotated the signing key",
		"Tomorrow the cron job moves to launchd",
		"Disabled legacy runner last week",
		"Updated token TTL this week",
		"Plan to drop fallback next week",
		"Migrated storage layout last month",
		"Switched parser behavior this month",
		"Deprecating old endpoint next month",
		"Seeing intermittent timeouts recently",
		"Restarted worker just now",
		"Flushed cache earlier today",
		"Ran compaction 2 hours ago",
		"Changed default port 1 day ago",
		"Rotated webhook secret 3 weeks ago",
		"Pinned base image 4 months ago",
		"Mixed case YESTERDAY and Last   Week",
	}
	for _, fact := range enCases {
		err := vault.CheckRelativeTime(fact, "")
		if err == nil {
			t.Fatalf("CheckRelativeTime(%q, \"\") = nil, want INVALID_ARGUMENT", fact)
		}
		ce, ok := memerr.As(err)
		if !ok || ce.Code != memerr.InvalidArgument {
			t.Fatalf("CheckRelativeTime(%q, \"\") error = %v, want INVALID_ARGUMENT", fact, err)
		}
	}
}

func TestCheckRelativeTimeExemptionsAndNonDeictics(t *testing.T) {
	allowed := []struct {
		name  string
		fact  string
		until string
	}{
		{
			name:  "until provided",
			fact:  "今天临时关闭告警，明天恢复",
			until: "2026-12-31",
		},
		{
			name:  "until with whitespace",
			fact:  "Temporarily disabled check today",
			until: " 2026-12-31 ",
		},
		{
			name: "explicit ISO date",
			fact: "2026-12-16 修复了昨天暴露的死锁",
		},
		{
			name: "explicit ISO date in backticks",
			fact: "Since `2026-12-16` build, recently observed timeouts stopped",
		},
		{
			name: "explicit Chinese date",
			fact: "2026年12月5日 切换到本地整理，上周已停用远端脚本",
		},
		{
			name: "explicit version",
			fact: "在 v0.18 之后，最近一次同步延迟消失",
		},
		{
			name: "explicit version in backticks",
			fact: "Fixed in `v0.18.1`, which was broken yesterday",
		},
		{
			name: "backtick code span single",
			fact: "CLI flag `--when yesterday` is rejected by validator",
		},
		{
			name: "backtick code span double",
			fact: "Literal `` `last week` `` token is preserved in tests",
		},
		{
			name: "general words not flagged",
			fact: "目前系统运行稳定，currently running locally and now using pure Go",
		},
		{
			name: "EN word boundary prevents substring false positive",
			fact: "Identifier today_report lives nowhere near yesterday_backup",
		},
	}

	for _, tc := range allowed {
		if err := vault.CheckRelativeTime(tc.fact, tc.until); err != nil {
			t.Errorf("%s: CheckRelativeTime(%q, %q) = %v, want nil", tc.name, tc.fact, tc.until, err)
		}
	}

	// Unmatched backtick must not swallow the rest of the sentence, and
	// relative time outside a matched code span must still be rejected.
	stillRejected := []struct {
		name string
		fact string
	}{
		{
			name: "unmatched backtick",
			fact: "Broken `yesterday in parser",
		},
		{
			name: "relative time outside code span",
			fact: "Fixed `today` option recently",
		},
		{
			name: "non-version word boundary does not exempt",
			fact: "dev1.2 failed yesterday",
		},
	}
	for _, tc := range stillRejected {
		err := vault.CheckRelativeTime(tc.fact, "")
		if err == nil {
			t.Errorf("%s: CheckRelativeTime(%q, \"\") = nil, want INVALID_ARGUMENT", tc.name, tc.fact)
			continue
		}
		if ce, ok := memerr.As(err); !ok || ce.Code != memerr.InvalidArgument {
			t.Errorf("%s: error = %v, want INVALID_ARGUMENT", tc.name, err)
		}
	}
}
