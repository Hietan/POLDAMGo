package diff

import "errors"

// CandidateTrees compares one representative per selected signature. Each
// pair is independent: never align unrelated candidates as adjacent siblings.
func CandidateTrees(before, after Source, methods *MethodReport, limit int) (*Report, error) {
	if methods == nil || methods.Schema != before.Version() || methods.Schema != after.Version() {
		return nil, errors.New("candidate trees require their original comparison inputs")
	}
	if limit < 0 {
		return nil, errors.New("negative result limit")
	}
	d := newEngine(before, after, Options{Tree: true, Mode: bothMode, Limit: limit})
	d.separate = make(map[int]int, len(methods.Candidates))
	for i := range methods.Candidates {
		c := &methods.Candidates[i]
		if c.BeforeNode != 0 && c.AfterNode != 0 {
			d.separate[c.BeforeNode] = c.AfterNode
		}
	}
	for i := range methods.Candidates {
		if err := d.focus(&methods.Candidates[i]); err != nil {
			return nil, err
		}
	}
	d.report.finalize()
	return &d.report, nil
}

// Candidate ID pairs already have a known local change. Check both local
// axes even if additive control hashes cancel out. Prune below this root.
func (d *engine) focus(c *MethodCandidate) error {
	d.resume(0)
	a, b, err := d.pair(c.BeforeNode, c.AfterNode)
	if err != nil {
		return err
	}
	if a.ID == 0 && b.ID == 0 {
		return errors.New("missing candidate node IDs")
	}
	if a.ID == 0 || b.ID == 0 {
		return d.unmatched(&a, &b)
	}
	d.report.Compared++
	children, err := d.detail(&a, &b, flow|param)
	if err != nil {
		return err
	}
	return d.visit(&children)
}
