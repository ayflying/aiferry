package usage

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"strings"
)

const SystemUserID uint64 = 1

func NewRequestID(prefix string) string {
	random := make([]byte, 12)
	_, _ = rand.Read(random)
	return prefix + "_" + hex.EncodeToString(random)
}

func ParseAttemptFlow(raw string) []AttemptFlowStep {
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	var result []AttemptFlowStep
	if err := json.Unmarshal([]byte(raw), &result); err != nil {
		return nil
	}
	return result
}

// IPLocator provides a read-only IP-to-location lookup for usage records.
type IPLocator interface {
	Lookup(ip string) string
}

func (s *sUsage) resolveIPLocation(ip, recorded string) string {
	if strings.TrimSpace(recorded) != "" {
		return recorded
	}
	if s.location == nil || strings.TrimSpace(ip) == "" {
		return ""
	}
	return s.location.Lookup(ip)
}

func (s *sUsage) populateIPLocations(items []LogView) {
	locations := make(map[string]string)
	for index := range items {
		if strings.TrimSpace(items[index].IPLocation) != "" {
			continue
		}
		ip := strings.TrimSpace(items[index].ClientIP)
		if ip == "" {
			continue
		}
		location, known := locations[ip]
		if !known {
			location = s.resolveIPLocation(ip, "")
			locations[ip] = location
		}
		items[index].IPLocation = location
	}
}
