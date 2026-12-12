package analytics

import "testing"

func TestClassifyAgent(t *testing.T) {
	cases := []struct {
		ua   string
		want AgentClass
	}{
		{"Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36", AgentHuman},
		{"Mozilla/5.0 (iPhone; CPU iPhone OS 18_1 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/18.1 Mobile/15E148 Safari/604.1", AgentHuman},
		{"Opera/9.80 (Windows NT 6.1) Presto/2.12.388 Version/12.18", AgentHuman},
		{"Mozilla/5.0 (compatible; Googlebot/2.1; +http://www.google.com/bot.html)", AgentSearch},
		{"Mozilla/5.0 (compatible; bingbot/2.0; +http://www.bing.com/bingbot.htm)", AgentSearch},
		{"Mozilla/5.0 (compatible; Applebot/0.1; +http://www.apple.com/go/applebot)", AgentSearch},
		{"Mozilla/5.0 AppleWebKit/537.36 (KHTML, like Gecko; compatible; GPTBot/1.2; +https://openai.com/gptbot)", AgentAI},
		{"Mozilla/5.0 AppleWebKit/537.36 (KHTML, like Gecko; compatible; ClaudeBot/1.0; +claudebot@anthropic.com)", AgentAI},
		{"Mozilla/5.0 AppleWebKit/537.36 (KHTML, like Gecko; compatible; OAI-SearchBot/1.0; +https://openai.com/searchbot)", AgentAI},
		{"Mozilla/5.0 AppleWebKit/537.36 (KHTML, like Gecko; compatible; PerplexityBot/1.0; +https://perplexity.ai/perplexitybot)", AgentAI},
		{"CCBot/2.0 (https://commoncrawl.org/faq/)", AgentAI},
		{"Feedly/1.0 (+http://www.feedly.com/fetcher.html; 3 subscribers)", AgentFeed},
		{"Inoreader/1.0 (+http://www.inoreader.com/feed-fetcher; 2 subscribers)", AgentFeed},
		{"facebookexternalhit/1.1 (+http://www.facebook.com/externalhit_uatext.php)", AgentBot},
		{"curl/8.4.0", AgentBot},
		{"python-requests/2.31.0", AgentBot},
		{"Go-http-client/1.1", AgentBot},
		{"Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 (KHTML, like Gecko) HeadlessChrome/120.0.0.0 Safari/537.36", AgentBot},
		{"SomeTool/1.0", AgentBot},
		{"", AgentBot},
	}
	for _, c := range cases {
		if got := ClassifyAgent(c.ua); got != c.want {
			t.Errorf("ClassifyAgent(%q) = %q, want %q", c.ua, got, c.want)
		}
	}
}
