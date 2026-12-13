package tree

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/Hietan/POLDAMGo/internal/cpphash"
	"github.com/Hietan/POLDAMGo/internal/selogger"
)

// libc++ needs the length and tail of the concatenated data up front.
// Keep references to static fragments rather than copying them per event.
type cppFrame struct {
	flow, args []string
	children   cppSums
	missing    bool
}

func (b *builder) newCPPFrame() *cppFrame {
	if b.spare == nil {
		return &cppFrame{}
	}
	f := b.spare
	b.spare = nil
	return f
}

func (b *builder) recycleCPP(f *cppFrame) {
	// Keep at most one small buffer pair per build, independent of stack depth.
	if b.spare != nil || cap(f.flow)+cap(f.args) > 4096 {
		return
	}
	clear(f.flow)
	clear(f.args)
	*f = cppFrame{flow: f.flow[:0], args: f.args[:0]}
	b.spare = f
}

func (b *builder) recordCPP(f *cppFrame, e *selogger.Event) error {
	if e.Kind != "CALL_PARAM" {
		if e.CPPFlow != "" {
			f.flow = append(f.flow, e.CPPFlow)
		}
		return nil
	}
	if f.missing {
		return nil
	}
	// The original attaches the outgoing call's parameters to its caller.
	typ := e.CPPParamType
	if typ == "Ljava/lang/String;" || typ == "java.lang.String" {
		return b.recordCPPString(f, e)
	}
	// Keep the legacy raw-value fallback for other types. References such
	// as ByteString and String[] must not fall through and hash a JVM ID.
	if !strings.Contains(typ, "String") && !strings.Contains(typ, "Ljava") {
		f.args = append(f.args, e.Value)
	}
	return nil
}

func (b *builder) recordCPPString(f *cppFrame, e *selogger.Event) error {
	id, err := strconv.ParseUint(e.Value, 10, 64)
	if err != nil {
		return fmt.Errorf("seq %d: invalid String argument ID %q", e.Seq, e.Value)
	}
	if id == 0 {
		return nil
	}
	if b.cppStrings == nil {
		b.cppStrings, err = readStrings(b.dir, func(_, raw string) string {
			// ObjectfileParser::parseStringLine uses the third comma-separated
			// token verbatim, including quotes and escapes.
			token, _, _ := strings.Cut(raw, ",")
			return token
		})
		if err != nil {
			return err
		}
	}
	if raw, ok := b.cppStrings[id]; ok {
		f.args = append(f.args, raw)
	} else {
		b.warnf("seq %d: missing String argument ID %d in LOG$String*.txt", e.Seq, id)
		f.missing = true
	}
	return nil
}

func (f *cppFrame) finish(n *Node, e *selogger.Event) {
	// Normal exits supply no FH or PH input. Preserve the C++ exceptional
	// event fragment but close the frame even when the public sample did not.
	if e.Kind == exceptionalExit {
		f.flow = append(f.flow, e.CPPFlow)
	}
	local := n.CPP
	if local == nil {
		local = &CPPHashes{}
	}
	local.FlowHash = digest64(cpphash.SumParts(f.flow))
	if !f.missing {
		local.ParamHash = digest64(cpphash.SumParts(f.args))
	}
	if n.CPP == nil {
		n.FlowHash, n.ParamHash = local.FlowHash, local.ParamHash
		n.ControlFlowHash, n.ControlParamHash = f.children.finish(n)
		return
	}
	local.ControlFlowHash, local.ControlParamHash = f.children.finish(n)
}
