package store

func (s *Store) WritePolicy(b []byte) error {
	unlock, err := s.Lock()
	if err != nil {
		return err
	}
	defer unlock()
	return s.atomicWrite(s.Path("policy.json"), b)
}

// IntroducesAgentEdit reports whether incoming reaches an agent edit that
// base does not. A new ref name or a merge into a staging branch cannot
// erase where the edit came from.
func (s *Store) IntroducesAgentEdit(base, incoming Hash) (bool, error) {
	if base == incoming {
		return false, nil
	}
	seen := map[Hash]bool{}
	if base != "" {
		var err error
		seen, err = s.ancestors(base)
		if err != nil {
			return false, err
		}
	}
	queue := []Hash{incoming}
	for len(queue) > 0 {
		h := queue[len(queue)-1]
		queue = queue[:len(queue)-1]
		if seen[h] {
			continue
		}
		seen[h] = true
		c, err := s.commit(h)
		if err != nil {
			return false, err
		}
		if c.Agent {
			return true, nil
		}
		queue = append(queue, c.Parents...)
	}
	return false, nil
}
