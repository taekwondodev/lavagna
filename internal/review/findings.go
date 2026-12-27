package review

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strings"
)

// LoadFindings reads an optional structured findings JSON file
// and merges any CLI-supplied acceptance criteria.
func LoadFindings(filePath string, cliACs []string) ([]ACItem, []Finding, string, error) {
	var (
		acs      []ACItem
		findings []Finding
		goal     string
	)

	if filePath != "" {
		f, err := os.Open(filePath)
		if err != nil {
			return nil, nil, "", fmt.Errorf("findings file: %w", err)
		}
		defer f.Close()
		b, err := io.ReadAll(io.LimitReader(f, MaxFindingsByte+1))
		if err != nil {
			return nil, nil, "", fmt.Errorf("findings file: %w", err)
		}
		if len(b) > MaxFindingsByte {
			return nil, nil, "", fmt.Errorf("findings file exceeds %d bytes", MaxFindingsByte)
		}
		trimmed := bytes.TrimSpace(b)
		if len(trimmed) > 0 && trimmed[0] == '[' {
			if err := json.Unmarshal(trimmed, &findings); err != nil {
				return nil, nil, "", fmt.Errorf("findings json: %w", err)
			}
		} else if len(trimmed) > 0 {
			var doc struct {
				Goal     string            `json:"goal"`
				ACs      []json.RawMessage `json:"acs"`
				Criteria []json.RawMessage `json:"acceptance_criteria"`
				Findings []Finding         `json:"findings"`
				Consider []Finding         `json:"consider"`
				Smells   []Finding         `json:"smell"`
				Rules    []Finding         `json:"rule_proposals"`
			}
			if err := json.Unmarshal(trimmed, &doc); err != nil {
				return nil, nil, "", fmt.Errorf("findings json: %w", err)
			}
			goal = strings.TrimSpace(doc.Goal)
			rawACs := append(doc.ACs, doc.Criteria...)
			for i, raw := range rawACs {
				var s string
				if json.Unmarshal(raw, &s) == nil && strings.TrimSpace(s) != "" {
					acs = append(acs, ACItem{ID: fmt.Sprintf("AC-%d", i+1), Text: strings.TrimSpace(s)})
					continue
				}
				var item ACItem
				if json.Unmarshal(raw, &item) == nil && strings.TrimSpace(item.Text) != "" {
					if item.ID == "" {
						item.ID = fmt.Sprintf("AC-%d", i+1)
					}
					acs = append(acs, item)
				}
			}
			findings = append(findings, doc.Findings...)
			for _, f := range doc.Consider {
				if f.Severity == "" {
					f.Severity = "consider"
				}
				findings = append(findings, f)
			}
			for _, f := range doc.Smells {
				if f.Severity == "" {
					f.Severity = "smell"
				}
				findings = append(findings, f)
			}
			for _, f := range doc.Rules {
				if f.Severity == "" {
					f.Severity = "rule-proposal"
				}
				findings = append(findings, f)
			}
		}
	}

	for i := range findings {
		if findings[i].ID == "" {
			findings[i].ID = fmt.Sprintf("F-%d", i+1)
		}
		if findings[i].Severity == "" {
			findings[i].Severity = "act_on"
		}
		if findings[i].Title == "" && findings[i].Detail != "" {
			findings[i].Title = findings[i].Detail
			findings[i].Detail = ""
		}
	}

	nextAC := len(acs) + 1
	for _, raw := range cliACs {
		text := strings.TrimSpace(raw)
		if text == "" {
			continue
		}
		id := fmt.Sprintf("AC-%d", nextAC)
		// Support "AC-1: text" prefix cleanly
		if idx := strings.Index(text, ":"); idx > 0 && idx <= 12 && strings.HasPrefix(strings.ToUpper(text[:idx]), "AC-") {
			id = strings.TrimSpace(text[:idx])
			text = strings.TrimSpace(text[idx+1:])
		}
		acs = append(acs, ACItem{ID: id, Text: text})
		nextAC++
	}

	return acs, findings, goal, nil
}

// AttachFindingCounts updates each DiffFile's FindingCount from path-matched findings.
func AttachFindingCounts(diff *DiffView, findings []Finding) {
	if diff == nil || len(findings) == 0 {
		return
	}
	counts := map[string]int{}
	for _, f := range findings {
		if f.Path != "" {
			counts[strings.TrimPrefix(f.Path, "./")]++
		}
	}
	for i := range diff.Files {
		diff.Files[i].FindingCount = counts[diff.Files[i].Path]
	}
}
