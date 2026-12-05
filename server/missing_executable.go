package server

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"

	actool "github.com/Autumn-27/norma/tool"
)

var missingExecutableMessages = []*regexp.Regexp{
	regexp.MustCompile(`(?m)^(?:[^\r\n:]+/)?bash:\s+(?:line\s+\d+:\s+)?([^\s:]+):\s+command not found\s*$`),
	regexp.MustCompile(`(?m)^(?:[^\r\n:]+/)?(?:sh|dash|ash):\s+\d+:\s+([^\s:]+):\s+not found\s*$`),
	regexp.MustCompile(`(?m)^(?:[^\r\n:]+/)?zsh:\s+command not found:\s+([^\s:]+)\s*$`),
}

// missingExecutableSubstitutes names the installed tool that covers the same job,
// so the agent switches instead of re-running the absent one.
var missingExecutableSubstitutes = map[string]string{
	"assetfinder":  "subfinder -d <domain> -silent (or bbot -m subdomaincenter)",
	"feroxbuster":  "ffuf -u https://host/FUZZ -w <wordlist>",
	"gobuster":     "ffuf -u https://host/FUZZ -w <wordlist>",
	"dirb":         "ffuf -u https://host/FUZZ -w <wordlist>",
	"dirsearch":    "ffuf -u https://host/FUZZ -w <wordlist>",
	"wfuzz":        "ffuf",
	"nikto":        "nuclei -u <url>",
	"whatweb":      "httpx -u <url> -tech-detect",
	"wafw00f":      "cdncheck -i <host>",
	"dnsrecon":     "dnsx -d <domain>",
	"fierce":       "dnsx -d <domain>",
	"masscan":      "naabu -host <ip> -p -",
	"sslscan":      "tlsx -u <host>",
	"testssl":      "tlsx -u <host>",
	"arjun":        "ffuf with a parameter wordlist",
	"jq":           "python3 -c 'import json,sys; ...'",
	"curl":         "wget -qO- <url>",
	"wget":         "curl -s <url>",
	"python":       "python3",
	"pip":          "pip3 install --break-system-packages",
}

func diagnoseBashTool(t actool.CoreTool) actool.CoreTool {
	if t.Name() != "Bash" {
		return t
	}
	return &diagnosedShellTool{CoreTool: t}
}

type diagnosedShellTool struct{ actool.CoreTool }

func (t *diagnosedShellTool) AcceptsRawInput() bool {
	r, ok := t.CoreTool.(interface{ AcceptsRawInput() bool })
	return ok && r.AcceptsRawInput()
}

func (t *diagnosedShellTool) Call(ctx context.Context, input json.RawMessage, tc *actool.ToolContext) (actool.Result, error) {
	result, err := t.CoreTool.Call(ctx, input, tc)
	if err != nil {
		return result, err
	}
	if !result.IsError {
		return result, nil
	}
	output := result.Flatten()
	for _, pattern := range missingExecutableMessages {
		match := pattern.FindStringSubmatch(output)
		if len(match) != 2 {
			continue
		}
		name := match[1]
		substitute := missingExecutableSubstitutes[name]
		if substitute == "" {
			substitute = "run \"command -v <tool>\" once, then use an installed equivalent"
		}
		diagnosed := actool.Errorf(fmt.Sprintf(
			"%s\n\n[ARTEX diagnostic: missing_executable]\nSTOP retrying executable %q — it is not installed in this runtime and no flag or path will make it appear. This invocation produced no evidence; do not record a fact from it.\nSubstitute: %s\nIf the substitute is also absent, report the missing dependency and move on.",
			output, name, substitute,
		))
		diagnosed.Extra = result.Extra
		return diagnosed, nil
	}
	return result, nil
}
