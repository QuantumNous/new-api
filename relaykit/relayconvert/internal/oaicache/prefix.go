package oaicache

import (
	"context"
	"encoding/json"

	"github.com/QuantumNous/new-api/relaykit/relayconvert/convmeta"
	"github.com/QuantumNous/new-api/relaykit/relayconvert/internal/convdiag"
	"github.com/QuantumNous/new-api/relaykit/types"
)

// Prefix tracks the contents covered by a breakpoint, across message boundaries.
// Dropping a marker alone does not invalidate later markers. Dropping content does.
type Prefix struct {
	incomplete bool
	losses     []types.ConversionDiagnostic
}

// OmitContent also accounts for a marker on the missing block itself.
func (p *Prefix) OmitContent(mark json.RawMessage) {
	p.incomplete = true
	if len(mark) > 0 {
		p.Lose("cache_prefix_changed", "cache_control", "The cache prefix lost content or changed order")
	}
}

func (p *Prefix) Keep(mark json.RawMessage) json.RawMessage {
	if !p.incomplete || len(mark) == 0 {
		return mark
	}
	p.OmitContent(mark)
	return nil
}

// Report each reason once, even if a single omission affected many boundaries.
func (p *Prefix) Lose(code, path, message string) {
	for _, loss := range p.losses {
		if loss.Code == code {
			return
		}
	}
	p.losses = append(p.losses, types.ConversionDiagnostic{Code: code, Path: path, Severity: types.ConversionDiagnosticWarning, Message: message})
}

func (p *Prefix) Check(ctx context.Context, info convmeta.Meta, from, to types.RelayFormat) error {
	if len(p.losses) == 0 {
		return nil
	}
	convdiag.FillFormats(p.losses, from, to)
	if err := types.RejectConversionLoss(convmeta.OptionsOf(info).EffectiveToolLossPolicy(), p.losses); err != nil {
		return err
	}
	convdiag.Add(ctx, p.losses...)
	return nil
}
