package billing_setting

import (
	"fmt"
	"maps"
	"math"
	"sort"
	"strings"

	"github.com/QuantumNous/new-api/pkg/billingexpr"
	"github.com/QuantumNous/new-api/pkg/jsplugin"
	"github.com/QuantumNous/new-api/setting/config"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"github.com/samber/lo"
)

const (
	BillingModeRatio        = "ratio"
	BillingModeTieredExpr   = "tiered_expr"
	BillingModeField        = "billing_mode"
	BillingExprField        = "billing_expr"
	PluginBillingExprOption = "billing_setting.plugin_billing_expr"

	TaskSourcePlugin      = "plugin"
	TaskSourceModel       = "model"
	TaskSourcePerCall     = "per_call"
	TaskSourceRatio       = "ratio"
	TaskPriceMissing      = "unconfigured"
	TaskPriceIncompatible = "incompatible"
	maxTaskExprSmokeTests = 64
)

// BillingSetting is managed by config.GlobalConfig.Register.
// DB keys: billing_setting.billing_mode, billing_setting.billing_expr,
// billing_setting.plugin_billing_expr
type BillingSetting struct {
	BillingMode       map[string]string `json:"billing_mode"`
	BillingExpr       map[string]string `json:"billing_expr"`
	PluginBillingExpr map[string]string `json:"plugin_billing_expr"`
}

var billingSetting = BillingSetting{
	BillingMode:       make(map[string]string),
	BillingExpr:       make(map[string]string),
	PluginBillingExpr: make(map[string]string),
}

func init() {
	config.GlobalConfig.Register("billing_setting", &billingSetting)
}

// ---------------------------------------------------------------------------
// Read accessors (hot path, must be fast)
// ---------------------------------------------------------------------------

func GetBillingMode(model string) string {
	if mode, ok := billingSetting.BillingMode[model]; ok {
		return mode
	}
	if _, ok := builtinBillingExpr[model]; ok {
		// Existing administrator-configured legacy prices take precedence over
		// a newly introduced built-in expression unless a mode was explicit.
		if ratio_setting.HasConfiguredModelRatio(model) {
			return BillingModeRatio
		}
		if _, configured := ratio_setting.GetModelPrice(model, false); configured {
			return BillingModeRatio
		}
		return BillingModeTieredExpr
	}
	return BillingModeRatio
}

func GetBillingExpr(model string) (string, bool) {
	if expr, ok := billingSetting.BillingExpr[model]; ok {
		return expr, true
	}
	if GetBillingMode(model) == BillingModeTieredExpr {
		expr, ok := builtinBillingExpr[model]
		return expr, ok
	}
	return "", false
}

func GetBuiltinBillingExpr(model string) (string, bool) {
	expression, ok := builtinBillingExpr[model]
	return expression, ok
}

func PluginBillingExprKey(pluginKey, model string) string {
	return pluginKey + "::" + model
}

func SplitPluginBillingExprKey(key string) (plugin, model string, ok bool) {
	plugin, model, ok = strings.Cut(key, "::")
	if !ok || !jsplugin.ValidPluginKey(plugin) || strings.TrimSpace(model) == "" {
		return "", "", false
	}
	return plugin, model, true
}

func GetPluginBillingExprCopy() map[string]string {
	return maps.Clone(billingSetting.PluginBillingExpr)
}

func GetPluginBillingExpr(pluginKey, model string) (string, bool) {
	expression, ok := billingSetting.PluginBillingExpr[PluginBillingExprKey(pluginKey, model)]
	return expression, ok
}

// PriceConfig is the effective pricing state of one model for one provider.
// A present zero price is distinct from an absent rate. Drafts and live settings
// use the same selection rules without publishing a draft to the relay.
type PriceConfig struct {
	Model                              string
	Override, Expression               string
	HasOverride, Tiered, HasExpression bool
	PerCall, Ratio                     bool
}

func CurrentPrice(model, pluginKey string) PriceConfig {
	price := PriceConfig{Model: model, Tiered: GetBillingMode(model) == BillingModeTieredExpr}
	if pluginKey != "" {
		price.Override, price.HasOverride = GetPluginBillingExpr(pluginKey, model)
	}
	if price.Tiered {
		price.Expression, price.HasExpression = GetBillingExpr(model)
	} else {
		_, price.PerCall = ratio_setting.GetModelPrice(model, false)
		_, price.Ratio, _ = ratio_setting.GetModelRatio(model)
	}
	return price
}

func (p PriceConfig) Ordinary() bool {
	if !p.Tiered {
		return p.PerCall || p.Ratio
	}
	return p.HasExpression && strings.TrimSpace(p.Expression) != "" && !billingexpr.UsedVars(p.Expression)["u"]
}

type TaskPrice struct {
	Model, Source, Expression string
	HasExpression, Tiered     bool
}

// TaskPrice selects the executing provider's price first, including a mapped
// target's override before the public name's model price. An explicit tiered
// mode on the public name blocks fallback even if its expression is missing.
func (p PriceConfig) TaskPrice(mapped PriceConfig, relaysModel bool) TaskPrice {
	for _, config := range [...]PriceConfig{p, mapped} {
		if config.HasOverride {
			return TaskPrice{Model: config.Model, Source: TaskSourcePlugin, Tiered: true, HasExpression: true, Expression: config.Override}
		}
	}
	if p.Tiered {
		return TaskPrice{Model: p.Model, Source: TaskSourceModel, Tiered: true, HasExpression: p.HasExpression, Expression: p.Expression}
	}
	if mapped.Tiered && mapped.HasExpression && strings.TrimSpace(mapped.Expression) != "" {
		return TaskPrice{Model: mapped.Model, Source: TaskSourceModel, Tiered: true, HasExpression: true, Expression: mapped.Expression}
	}
	price := TaskPrice{Model: p.Model}
	if _, fallback := ratio_setting.GetDefaultModelPriceMap()[p.Model]; p.PerCall || fallback {
		price.Source = TaskSourcePerCall
	} else if p.Ratio && !relaysModel {
		price.Source = TaskSourceRatio
	}
	return price
}

func ResolveTaskPrice(pluginKey, model, mappedModel string, relaysModel bool) TaskPrice {
	price := CurrentPrice(model, pluginKey)
	var mapped PriceConfig
	if !price.HasOverride && mappedModel != "" && mappedModel != model {
		mapped = CurrentPrice(mappedModel, pluginKey)
	}
	return price.TaskPrice(mapped, relaysModel)
}

func ResolveTaskBillingExpr(pluginKey, model, mappedModel string) (expression string, overridden, ok bool) {
	price := ResolveTaskPrice(pluginKey, model, mappedModel, false)
	return price.Expression, price.Source == TaskSourcePlugin, price.HasExpression
}

// Issue distinguishes a missing task price from a price that names fields
// unavailable to this provider. A legacy price without u() needs no schema.
func (price TaskPrice) Issue(relaysModel bool, schema map[string]jsplugin.UsageFieldSchema) string {
	if price.Source == "" {
		return TaskPriceMissing
	}
	if !price.Tiered {
		return ""
	}
	if !price.HasExpression || !TaskPriceExpr(price.Expression, price.Source == TaskSourcePlugin, relaysModel) || billingexpr.UsesFixedPricing(price.Expression) {
		return TaskPriceMissing
	}
	if !TaskExprCompatible(price.Expression, schema) {
		return TaskPriceIncompatible
	}
	return ""
}

// TaskExprCompatible checks the schema contract even for usage references in
// branches that the current request would not evaluate. Chat request
// quantities never price a task: tasks have none, so token counts would read 0
// and image_count 1.
func TaskExprCompatible(expression string, schema map[string]jsplugin.UsageFieldSchema) bool {
	if strings.TrimSpace(expression) == "" {
		return false
	}
	if _, err := billingexpr.CompileFromCache(expression); err != nil {
		return false
	}
	for key := range billingexpr.UsedUsageKeys(expression) {
		if _, exists := schema[key]; !exists {
			return false
		}
	}
	return !billingexpr.UsesFixedPricing(expression) && !billingexpr.UsesChatQuantities(expression)
}

// TaskPriceExpr reports whether expression can be a plugin's task price. An
// expression reading chat request quantities cannot. A plugin's own price
// always is one; a model-level expression without u() is the chat price of a
// model the plugin also relays, so that plugin's tasks need their own price.
func TaskPriceExpr(expression string, overridden, relaysModel bool) bool {
	if billingexpr.UsesChatQuantities(expression) {
		return false
	}
	return overridden || !relaysModel || billingexpr.UsedVars(expression)["u"]
}

func GetBuiltinBillingExprCopy() map[string]string {
	return lo.Assign(builtinBillingExpr)
}

func GetBillingModeCopy() map[string]string {
	modes := lo.Assign(billingSetting.BillingMode)
	for model := range builtinBillingExpr {
		if _, configured := modes[model]; !configured && GetBillingMode(model) == BillingModeTieredExpr {
			modes[model] = BillingModeTieredExpr
		}
	}
	return modes
}

func GetBillingExprCopy() map[string]string {
	expressions := lo.Assign(billingSetting.BillingExpr)
	for model := range builtinBillingExpr {
		if _, configured := expressions[model]; configured {
			continue
		}
		if expression, ok := GetBillingExpr(model); ok {
			expressions[model] = expression
		}
	}
	return expressions
}

func GetPricingSyncData(base map[string]any) map[string]any {
	extra := make(map[string]any, 2)
	if modes := GetBillingModeCopy(); len(modes) > 0 {
		extra[BillingModeField] = modes
	}
	if exprs := GetBillingExprCopy(); len(exprs) > 0 {
		extra[BillingExprField] = exprs
	}
	return lo.Assign(base, extra)
}

// ---------------------------------------------------------------------------
// Smoke test (called externally for validation before save)
// ---------------------------------------------------------------------------

func SmokeTestExpr(exprStr string) error {
	return smokeTestExpr(exprStr)
}

func smokeTestExpr(exprStr string) error {
	if _, err := billingexpr.CompileFromCache(exprStr); err != nil {
		return err
	}
	usageKeys := billingexpr.UsedUsageKeys(exprStr)
	if len(usageKeys) > 0 {
		sortedKeys := make([]string, 0, len(usageKeys))
		for key := range usageKeys {
			sortedKeys = append(sortedKeys, key)
		}
		sort.Strings(sortedKeys)
		return fmt.Errorf("expression references usage keys %v but the model has no task plugin usage schema", sortedKeys)
	}

	vectors := []billingexpr.TokenParams{
		{P: 0, C: 0, Len: 0},
		{P: 1000, C: 1000, Len: 1000},
		{P: 100000, C: 100000, Len: 100000},
		{P: 1000000, C: 1000000, Len: 1000000},
		{P: 300, C: 100, Len: 1000, CR: 100, Img: 400, ImgCR: 200},
		{P: 600, C: 150, Len: 1000, CR: 100, CRExp: 300, R: 350},
		{P: 800, C: 50, Len: 1000, AI: 200, AO: 50},
		{Len: math.MaxInt32, ImgCR: math.MaxInt32, CRExp: math.MaxInt32, R: math.MaxInt32},
	}

	for _, v := range vectors {
		for _, request := range billingExprSmokeRequests() {
			result, _, err := billingexpr.RunExprWithRequest(exprStr, v, request)
			if err != nil {
				return fmt.Errorf("vector {p=%g, c=%g}: run failed: %w", v.P, v.C, err)
			}
			if math.IsNaN(result) || math.IsInf(result, 0) || result < 0 {
				return fmt.Errorf("vector {p=%g, c=%g}: result must be finite and non-negative, got %f", v.P, v.C, result)
			}
		}
	}
	return nil
}

// SmokeTestTaskExpr validates a task usage expression against the usage facts
// declared by its plugin. Literal u() keys must be declared; dynamic calls are
// still exercised by the generated runtime vectors when possible.
func SmokeTestTaskExpr(exprStr string, schema map[string]jsplugin.UsageFieldSchema) error {
	if _, err := billingexpr.CompileFromCache(exprStr); err != nil {
		return err
	}
	if billingexpr.UsesFixedPricing(exprStr) {
		return fmt.Errorf("fixed pricing is not supported for task usage expressions")
	}
	if billingexpr.UsesChatQuantities(exprStr) {
		return fmt.Errorf("task usage expressions cannot read chat request quantities such as token counts or image_count")
	}
	for key := range billingexpr.UsedUsageKeys(exprStr) {
		if _, declared := schema[key]; !declared {
			return fmt.Errorf("usage key %q is not declared by the task plugin", key)
		}
	}

	for _, usage := range taskUsageSmokeVectors(schema) {
		for _, request := range billingExprSmokeRequests() {
			request.Usage = usage
			result, _, err := billingexpr.RunExprWithRequest(exprStr, billingexpr.TokenParams{}, request)
			if err != nil {
				return fmt.Errorf("usage vector %v: run failed: %w", usage, err)
			}
			if math.IsNaN(result) || math.IsInf(result, 0) || result < 0 {
				return fmt.Errorf("usage vector %v: result must be finite and non-negative, got %f", usage, result)
			}
		}
	}
	return nil
}

type usageSmokeDimension struct {
	name   string
	values []any
}

func taskUsageSmokeVectors(schema map[string]jsplugin.UsageFieldSchema) []map[string]any {
	names := make([]string, 0, len(schema))
	for name := range schema {
		names = append(names, name)
	}
	sort.Strings(names)

	dimensions := make([]usageSmokeDimension, 0, len(names))
	for _, name := range names {
		field := schema[name]
		if len(field.Enum) > 0 {
			values := make([]any, len(field.Enum))
			for index, value := range field.Enum {
				values[index] = value
			}
			dimensions = append(dimensions, usageSmokeDimension{name: name, values: values})
			continue
		}
		if field.Type == "boolean" {
			dimensions = append(dimensions, usageSmokeDimension{name: name, values: []any{false, true}})
			continue
		}
		dimensions = append(dimensions, usageSmokeDimension{
			name:   name,
			values: []any{float64(0), float64(1), float64(field.NumberLimit())},
		})
	}

	if usageSmokeCombinationCount(dimensions, maxTaskExprSmokeTests) > maxTaskExprSmokeTests {
		for index := range dimensions {
			field := schema[dimensions[index].name]
			if len(field.Enum) <= 2 {
				continue
			}
			dimensions[index].values = []any{field.Enum[0], field.Enum[len(field.Enum)-1]}
		}
	}

	vectors := make([]map[string]any, 0, maxTaskExprSmokeTests)
	var appendVectors func(int, map[string]any)
	appendVectors = func(index int, current map[string]any) {
		if len(vectors) >= maxTaskExprSmokeTests {
			return
		}
		if index == len(dimensions) {
			vector := make(map[string]any, len(current))
			maps.Copy(vector, current)
			vectors = append(vectors, vector)
			return
		}
		for _, value := range dimensions[index].values {
			current[dimensions[index].name] = value
			appendVectors(index+1, current)
		}
		delete(current, dimensions[index].name)
	}
	appendVectors(0, make(map[string]any, len(dimensions)))

	combinationCount := usageSmokeCombinationCount(dimensions, maxTaskExprSmokeTests)
	if combinationCount > maxTaskExprSmokeTests && len(vectors) > 0 {
		last := make(map[string]any, len(dimensions))
		for _, dimension := range dimensions {
			last[dimension.name] = dimension.values[len(dimension.values)-1]
		}
		vectors[len(vectors)-1] = last
	}
	return vectors
}

func usageSmokeCombinationCount(dimensions []usageSmokeDimension, stopAfter int) int {
	count := 1
	for _, dimension := range dimensions {
		if len(dimension.values) == 0 {
			return 0
		}
		if count > stopAfter/len(dimension.values) {
			return stopAfter + 1
		}
		count *= len(dimension.values)
	}
	return count
}

func billingExprSmokeRequests() []billingexpr.RequestInput {
	return []billingexpr.RequestInput{
		{},
		{
			Headers: map[string]string{
				"anthropic-beta": "fast-mode-2026-02-01",
			},
			Body: []byte(`{"service_tier":"fast","stream_options":{"include_usage":true},"messages":[1,2,3,4,5,6,7,8,9,10,11,12,13,14,15,16,17,18,19,20,21]}`),
		},
	}
}
