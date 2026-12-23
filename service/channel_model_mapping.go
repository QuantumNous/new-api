package service

import (
	"errors"
	"maps"
	"slices"
	"strings"
	"unicode"

	"github.com/MoeForge/moego/regexp"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/setting/reasoning"
)

// Additions use provider IDs, removals use published names. This keeps the
// ignore list stable even when one target has several independent aliases.
type ChannelModelMappingPlan struct {
	Add       []string          `json:"add_models"`
	Remove    []string          `json:"remove_models"`
	Aliases   map[string]string `json:"aliases"`
	Targets   map[string]string `json:"targets"`
	Conflicts []string          `json:"conflicts"`
	Ignored   []string          `json:"ignored"`
}

func ValidChannelModelName(name string) bool {
	return len(name) > 0 && len(name) <= 255 && strings.TrimSpace(name) == name && !strings.Contains(name, ",") && strings.IndexFunc(name, unicode.IsControl) < 0
}

func ValidateUpstreamModelMappingRule(r *dto.UpstreamModelMappingRule) error {
	if r == nil {
		return nil
	}
	switch r.Type {
	case "add-prefix", "add-suffix":
		if ValidChannelModelName(r.Value) {
			return nil
		}
	case "strip-prefix", "strip-suffix":
		if len(r.Values) > 0 {
			for _, v := range r.Values {
				if !ValidChannelModelName(v) {
					return errors.New("Invalid model naming rule")
				}
			}
			return nil
		}
	case "replace":
		if ValidChannelModelName(r.Find) && (r.ReplaceWith == "" || ValidChannelModelName(r.ReplaceWith)) {
			return nil
		}
	}
	return errors.New("Invalid model naming rule")
}

func DeriveUpstreamModelAlias(name string, r *dto.UpstreamModelMappingRule) string {
	if r == nil {
		return name
	}
	switch r.Type {
	case "add-prefix":
		return r.Value + name
	case "add-suffix":
		return name + r.Value
	case "strip-prefix":
		for _, v := range r.Values {
			if rest, ok := strings.CutPrefix(name, v); ok {
				return rest
			}
		}
	case "strip-suffix":
		for _, v := range r.Values {
			if rest, ok := strings.CutSuffix(name, v); ok {
				return rest
			}
		}
	case "replace":
		return strings.ReplaceAll(name, r.Find, r.ReplaceWith)
	}
	return name
}

func BuildChannelModelMappingPlan(s *model.ChannelModelState, upstream []string, settings dto.ChannelOtherSettings) (ChannelModelMappingPlan, error) {
	p := ChannelModelMappingPlan{Aliases: map[string]string{}, Targets: map[string]string{}}
	rule := settings.UpstreamModelMappingRule
	if err := ValidateUpstreamModelMappingRule(rule); err != nil {
		return p, err
	}
	if len(upstream) == 0 {
		return p, errors.New("No upstream models returned")
	}
	available := map[string]bool{}
	for _, name := range upstream {
		if !ValidChannelModelName(name) {
			return p, errors.New("Invalid upstream model name")
		}
		available[name] = true
	}
	covered := map[string]bool{}
	published := map[string]bool{}
	for _, name := range s.Models {
		covered[name] = true
		published[name] = true
	}
	referenced := s.MappingReferences()
	for alias := range s.Mapping {
		final, err := model.ResolveChannelModel(s.Mapping, alias)
		if err != nil {
			return p, err
		}
		covered[final] = true
	}
	ownedOriginals := map[string]bool{}
	for alias, e := range s.Managed {
		if s.Mapping[alias] != e.Target {
			continue
		}
		if e.OwnsOriginal {
			ownedOriginals[e.Target] = true
		}
		target, err := model.ResolveChannelModel(s.Mapping, alias)
		if err != nil {
			return p, err
		}
		if available[target] || (e.Source == model.MappingRule && rule != nil && !rule.Enabled) {
			continue
		}
		if referenced[alias] {
			p.Conflicts = append(p.Conflicts, alias)
			continue
		}
		p.Targets[alias] = target
		p.Remove = append(p.Remove, alias)
	}
	slices.Sort(p.Remove)
	// Unmapped historical names retain the existing manual removal workflow.
	for _, name := range s.Models {
		if !available[name] && s.Mapping[name] == "" && s.Mapping[reasoning.BaseModelName(name)] == "" && !ownedOriginals[name] {
			p.Remove = append(p.Remove, name)
		}
	}
	candidates := map[string][]string{}
	// Keep the exact names for relay lookup. Only the routing index may
	// consider different spellings of an alias to be the same model.
	ignoreCase := false
	folded := map[string]string{}
	if rule != nil && rule.Enabled {
		var err error
		ignoreCase, err = model.AbilityModelIgnoresCase()
		if err != nil {
			return p, err
		}
		if ignoreCase {
			for name := range published {
				folded[strings.ToLower(name)] = name
			}
			if rule.KeepOriginal {
				for name := range available {
					folded[strings.ToLower(name)] = name
				}
			}
		}
	}
	reservedBases := map[string]bool{}
	for name := range available {
		if base := reasoning.BaseModelName(name); base != name {
			reservedBases[base] = true
		}
	}
	for _, name := range upstream {
		if slices.ContainsFunc(settings.UpstreamModelUpdateIgnoredModels, func(pattern string) bool {
			if expr, ok := strings.CutPrefix(pattern, "regex:"); ok {
				matched, err := regexp.MatchString(strings.TrimSpace(expr), name)
				return err == nil && matched
			}
			return pattern == name
		}) {
			p.Ignored = append(p.Ignored, name)
			continue
		}
		if rule == nil {
			if s.Mapping[name] != "" || s.Mapping[reasoning.BaseModelName(name)] != "" {
				p.Conflicts = append(p.Conflicts, name)
			} else if !covered[name] {
				p.Add = append(p.Add, name)
			}
			continue
		}
		if !rule.Enabled {
			continue
		}
		alias := DeriveUpstreamModelAlias(name, rule)
		if alias == name && !rule.KeepOriginal {
			p.Ignored = append(p.Ignored, name)
			continue
		}
		if !ValidChannelModelName(alias) {
			p.Conflicts = append(p.Conflicts, name)
			continue
		}
		if e, ok := s.Managed[alias]; ok && e.Target == name && published[alias] {
			continue
		}
		// An existing manual alias or a target used in another chain is never claimed.
		if _, reserved := s.Mapping[alias]; reserved || published[alias] || s.Mapping[name] != "" || s.Mapping[reasoning.BaseModelName(name)] != "" || (alias != name && (referenced[alias] || available[alias] || reservedBases[alias])) {
			if s.Mapping[alias] != name && !(alias == name && published[alias]) {
				p.Conflicts = append(p.Conflicts, name)
			}
			continue
		}
		key := alias
		if ignoreCase {
			key = strings.ToLower(alias)
			if existing := folded[key]; existing != "" && existing != alias && (rule.KeepOriginal || existing != name) {
				p.Conflicts = append(p.Conflicts, name)
				continue
			}
		}
		candidates[key] = append(candidates[key], name)
	}
	if rule != nil && rule.Enabled {
		for _, name := range upstream {
			alias := DeriveUpstreamModelAlias(name, rule)
			key := alias
			if ignoreCase {
				key = strings.ToLower(alias)
			}
			names := candidates[key]
			if !slices.Contains(names, name) {
				continue
			}
			if len(names) > 1 {
				p.Conflicts = append(p.Conflicts, name)
				continue
			}
			p.Aliases[name] = alias
			p.Add = append(p.Add, name)
		}
	}
	slices.Sort(p.Conflicts)
	return p, nil
}

func ApplyChannelModelMappingPlan(s *model.ChannelModelState, p ChannelModelMappingPlan, rule *dto.UpstreamModelMappingRule, add, remove []string) error {
	for _, alias := range remove {
		if _, managed := p.Targets[alias]; managed {
			if !s.RemoveManaged(alias) {
				return errors.New("Model mapping is still referenced")
			}
		} else if s.Mapping[alias] == "" {
			s.Models = slices.DeleteFunc(s.Models, func(m string) bool { return m == alias })
		}
	}
	published := make(map[string]bool, len(s.Models))
	for _, name := range s.Models {
		published[name] = true
	}
	for _, name := range add {
		alias := p.Aliases[name]
		if alias == "" || alias == name {
			if !published[name] {
				s.Models = append(s.Models, name)
			}
			continue
		}
		if rule == nil || !rule.Enabled || s.Mapping[alias] != "" {
			return errors.New("Model mapping conflict")
		}
		entry := model.ManagedModelMapping{Target: name, Source: model.MappingRule}
		if rule.KeepOriginal && !published[name] {
			s.Models = append(s.Models, name)
			entry.OwnsOriginal = true
		}
		s.Models = append(s.Models, alias)
		published[alias] = true
		s.Mapping[alias] = name
		s.Managed[alias] = entry
	}
	return nil
}

// A scheduled miss must be confirmed by a second valid scheduled observation.
func ManagedRemovals(s *model.ChannelModelState, p ChannelModelMappingPlan, settings *dto.ChannelOtherSettings) []string {
	previous := settings.UpstreamModelMappingMissing
	settings.UpstreamModelMappingMissing = nil
	if !settings.UpstreamModelUpdateCheckEnabled || !settings.UpstreamModelUpdateAutoSyncEnabled || !settings.UpstreamModelUpdateAutoRemoveManaged {
		return nil
	}
	settings.UpstreamModelMappingMissing = maps.Clone(p.Targets)
	n := len(p.Targets)
	if n >= 20 || (n >= 3 && n*100 >= len(s.Managed)*30) {
		return nil
	}
	var remove []string
	surviving := slices.Clone(s.Models)
	for _, alias := range p.Remove {
		target, ok := p.Targets[alias]
		if !ok || previous[alias] != target {
			continue
		}
		remove = append(remove, alias)
		entry := s.Managed[alias]
		surviving = slices.DeleteFunc(surviving, func(m string) bool { return m == alias || entry.OwnsOriginal && m == entry.Target })
	}
	if len(surviving) == 0 {
		return nil
	}
	return remove
}
