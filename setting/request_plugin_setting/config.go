package request_plugin_setting

import (
	"cmp"
	"encoding/json"
	"slices"
	"sync"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/relaykit/match"
	"github.com/QuantumNous/new-api/setting/config"
)

// InstancesOption is the option key of the instance list.
const InstancesOption = "request_plugin_setting.instances"

// Instance is one configured use of a request plugin. Global instances run
// on every request, group instances on the requests of their groups, and a
// channel runs the instances its request_plugins setting lists. Models
// narrows any of them by exact client model name or re: expression. An
// empty list accepts every model. Failure handling follows meta.optional;
// the required member of older saved lists is dropped on load.
//
// A plugin scope instance runs where its plugin's meta.scope says instead,
// on every channel and model that fits it, new ones included, but only where
// the scope an administrator confirmed holds the request too: a plugin
// update that narrows its scope applies at once, and one that widens it
// reaches the new requests once an administrator confirms it again.
type Instance struct {
	ID      string          `json:"id"`
	Name    string          `json:"name"`
	Plugin  string          `json:"plugin"`
	Enabled bool            `json:"enabled"`
	Global  bool            `json:"global"`
	Groups  []string        `json:"groups"`
	Models  []string        `json:"models"`
	Config  json.RawMessage `json:"config"`
	// Derived on config load. Reading it on every request would scan the
	// whole keyword list just to decide whether to buffer a reply.
	BuiltinReplyOff bool `json:"-"`
	// Only this exact plugin source may read inline Base64 in this instance.
	MediaReadHash string `json:"media_read_hash,omitempty"`
	// PluginScope is the confirmed scope of a plugin scope instance; nil for
	// an instance placed by hand.
	PluginScope *Scope `json:"plugin_scope,omitempty"`
}

// Scope holds the model rules and channel types an administrator confirmed.
// An empty list leaves that side open.
type Scope struct {
	Models       []string `json:"models"`
	ChannelTypes []int    `json:"channel_types"`
	// Written by the host when a confirmation includes regexes. Older
	// confirmations granted only literal names, even those starting in re:.
	ModelRuleVersion int `json:"model_rule_version,omitempty"`
}

// Instances is the stored instance list. Every load replaces the whole list
// under instancesMu, so a request keeps a consistent list it read once.
type Instances []Instance

var instancesMu sync.RWMutex

func (list *Instances) UnmarshalJSON(data []byte) error {
	var decoded []Instance
	if err := common.Unmarshal(data, &decoded); err != nil {
		return err
	}
	for index := range decoded {
		// Only these built-ins pass every reply unless explicitly enabled.
		// Leave unrecognized configurations to the plugin.
		switch decoded[index].Plugin {
		case "content-moderation", "request-filter", "request-redact":
			raw := decoded[index].Config
			var fields map[string]json.RawMessage
			if len(raw) == 0 || (common.Unmarshal(raw, &fields) == nil && fields != nil) {
				flag, present := fields["replies"]
				decoded[index].BuiltinReplyOff = !present || string(flag) == "false"
			}
		}
		// Lists saved before models existed read as every model.
		if decoded[index].Models == nil {
			decoded[index].Models = []string{}
		}
		// Import old approvals as exact rules. A declaration with the same
		// text now describes a different scope and needs the usual review.
		scope := decoded[index].PluginScope
		if scope == nil || scope.ModelRuleVersion != 0 {
			continue
		}
		for i, name := range scope.Models {
			if rule := match.LiteralModelRule(name); rule != name {
				scope.Models[i] = rule
				scope.ModelRuleVersion = 1
			}
		}
	}
	instancesMu.Lock()
	*list = decoded
	instancesMu.Unlock()
	return nil
}

type RequestPluginSetting struct {
	Instances Instances `json:"instances"`
}

var requestPluginSetting = RequestPluginSetting{Instances: Instances{}}

func init() {
	config.GlobalConfig.Register("request_plugin_setting", &requestPluginSetting)
}

// GetInstances returns the instance list in option order. The list is shared
// and must not be changed.
func GetInstances() []Instance {
	instancesMu.RLock()
	defer instancesMu.RUnlock()
	return requestPluginSetting.Instances
}

// Both manual filters and plugin scopes check the full client name and
// its base without trailing modifiers.
func matchesClientModel(rules []string, model, base string) bool {
	return len(rules) == 0 || match.ModelRule.Any(model, rules) || base != model && match.ModelRule.Any(base, rules)
}

// MatchesModel applies the administrator's filter to a manually placed instance.
func (i *Instance) MatchesModel(model, base string) bool {
	return matchesClientModel(i.Models, model, base)
}

// Covers reports whether the scope holds a request for model, whose name
// without its @ modifiers is base, sent through a channel of channelType; 0
// before a channel is selected, when only a scope without channel types
// holds it.
func (s *Scope) Covers(model, base string, channelType int) bool {
	if !matchesClientModel(s.Models, model, base) {
		return false
	}
	return len(s.ChannelTypes) == 0 || channelType > 0 && slices.Contains(s.ChannelTypes, channelType)
}

// Equal reports whether the scope holds the same models and channel types,
// in any order.
func (s *Scope) Equal(models []string, channelTypes []int) bool {
	return sameItems(s.Models, models) && sameItems(s.ChannelTypes, channelTypes)
}

func sameItems[T cmp.Ordered](a, b []T) bool {
	if len(a) != len(b) {
		return false
	}
	if slices.Equal(a, b) {
		return true
	}
	// Compare the rules themselves, including multiplicity, without
	// changing the order shown to the administrator.
	a, b = slices.Clone(a), slices.Clone(b)
	slices.Sort(a)
	slices.Sort(b)
	return slices.Equal(a, b)
}

// Clone normalizes the confirmation for storage. The version is derived
// from the confirmed strings, independent of any client-supplied value.
func (s *Scope) Clone() *Scope {
	confirmed := &Scope{Models: append([]string{}, s.Models...), ChannelTypes: append([]int{}, s.ChannelTypes...)}
	if slices.ContainsFunc(s.Models, match.IsModelRegex) {
		confirmed.ModelRuleVersion = 1
	}
	return confirmed
}
