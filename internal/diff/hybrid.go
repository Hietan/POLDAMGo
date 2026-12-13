package diff

import "github.com/Hietan/POLDAMGo/internal/tree"

// Evidence keeps each independent observation, even if the other profile
// cannot compare that axis. Values describe a paired call, never an edit.
type Evidence struct {
	CPPFH  string `json:"cpp_fh"`
	CPPPH  string `json:"cpp_ph"`
	CPPCFH string `json:"cpp_cfh"`
	CPPCPH string `json:"cpp_cph"`
	V2FH   string `json:"v2_fh"`
	V2PH   string `json:"v2_ph"`
	V2CFH  string `json:"v2_cfh"`
	V2CPH  string `json:"v2_cph"`
}

func sameFlow(a, b *tree.Node) bool {
	if !equal(a.ControlFlowHash, b.ControlFlowHash) {
		return false
	}
	if a.CPP == nil || b.CPP == nil {
		return a.CPP == b.CPP
	}
	return equal(a.CPP.ControlFlowHash, b.CPP.ControlFlowHash)
}

func sameParam(a, b *tree.Node) bool {
	if !equal(a.ControlParamHash, b.ControlParamHash) {
		return false
	}
	if a.CPP == nil || b.CPP == nil {
		return a.CPP == b.CPP
	}
	return equal(a.CPP.ControlParamHash, b.CPP.ControlParamHash)
}

func (d *engine) evidence(a, b *tree.Node) *Evidence {
	if d.report.Schema != tree.HybridVersion {
		return nil
	}
	f, p := d.opts.Mode != paramMode, d.opts.Mode != flowMode
	return &Evidence{
		CPPFH: state(
			f,
			a.CPP.FlowHash,
			b.CPP.FlowHash,
		),
		CPPPH: state(p, a.CPP.ParamHash, b.CPP.ParamHash),
		CPPCFH: state(
			f,
			a.CPP.ControlFlowHash,
			b.CPP.ControlFlowHash,
		),
		CPPCPH: state(p, a.CPP.ControlParamHash, b.CPP.ControlParamHash),
		V2FH:   state(f, a.FlowHash, b.FlowHash),
		V2PH:   state(p, a.ParamHash, b.ParamHash),
		V2CFH: state(
			f,
			a.ControlFlowHash,
			b.ControlFlowHash,
		),
		V2CPH: state(p, a.ControlParamHash, b.ControlParamHash),
	}
}

func mergeState(x, y string) string {
	switch {
	case x == changed || y == changed:
		return changed
	case x == unknown || y == unknown:
		return unknown
	default:
		return x
	}
}

func (e *Evidence) merged() (fh, ph, cfh, cph string) {
	return mergeState(e.CPPFH, e.V2FH), mergeState(e.CPPPH, e.V2PH),
		mergeState(e.CPPCFH, e.V2CFH), mergeState(e.CPPCPH, e.V2CPH)
}

func (e *Evidence) partial(quick bool) bool {
	if e == nil {
		return false
	}
	if quick {
		return e.CPPCFH == unknown || e.CPPCPH == unknown || e.V2CFH == unknown ||
			e.V2CPH == unknown
	}
	return e.CPPFH == unknown || e.CPPPH == unknown || e.V2FH == unknown || e.V2PH == unknown
}

func (e *Evidence) deltas(active int, quick bool) (flowDelta, paramDelta string) {
	f, p, cf, cp := e.merged()
	if quick {
		f, p = cf, cp
	}
	if active&flow != 0 && f != statusEqual {
		flowDelta = f
	}
	if active&param != 0 && p != statusEqual {
		paramDelta = p
	}
	return flowDelta, paramDelta
}

func sameEvidence(a, b *Evidence) bool {
	return a == b || a != nil && b != nil && *a == *b
}

func validEvidence(r *Report, b *Branch) bool {
	e := b.Evidence
	if r.Schema != tree.HybridVersion || b.Before == 0 || b.After == 0 {
		return e == nil
	}
	if e == nil {
		return false
	}
	f, p, cf, cp := e.merged()
	return f == b.FH && p == b.PH && cf == b.CFH && cp == b.CPH && e.validAxes(r.Mode)
}

func (e *Evidence) validAxes(mode string) bool {
	for i, s := range []string{e.CPPFH, e.CPPPH, e.CPPCFH, e.CPPCPH, e.V2FH, e.V2PH, e.V2CFH, e.V2CPH} {
		disabled := i%2 == 0 && mode == paramMode || i%2 == 1 && mode == flowMode
		if (s == notSelected) != disabled {
			return false
		}
		switch s {
		case notSelected, statusEqual, unknown, changed:
		default:
			return false
		}
	}
	return true
}
