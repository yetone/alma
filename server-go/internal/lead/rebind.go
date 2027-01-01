package lead

import (
	"context"
	"slices"
	"strings"
)

// RebindLead atomically moves a lead record (and its pending reports, notes,
// handoffs, and child parent links) from oldRef to newRef when an underlying
// thread is rotated (e.g. a Bot Room member's hidden lane thread).
//
// Returns false without touching disk when oldRef is invalid, equal to newRef,
// or not a tracked lead.
func (s *Service) RebindLead(ctx context.Context, oldRef, newRef string) bool {
	if s == nil {
		return false
	}
	oldRef = canonicalRef(oldRef)
	newRef = canonicalRef(newRef)
	if oldRef == "" || newRef == "" || oldRef == newRef {
		return false
	}
	newP := ParseRef(newRef)
	if newP == nil {
		return false
	}

	s.lock()
	old := s.leads[oldRef]
	if old == nil {
		s.mu.Unlock()
		return false
	}

	now := s.now()
	if dst := s.leads[newRef]; dst == nil {
		delete(s.leads, oldRef)
		old.Ref = newRef
		old.Updated = now
		old.Children = slices.DeleteFunc(old.Children, func(c *childRec) bool {
			return canonicalRef(c.Ref) == newRef
		})
		s.leads[newRef] = old
		replaced := false
		for i, k := range s.order {
			if k == oldRef {
				s.order[i] = newRef
				replaced = true
				break
			}
		}
		if !replaced {
			s.order = append(s.order, newRef)
		}
	} else {
		dst.Active = dst.Active || old.Active
		dst.Held = dst.Held || old.Held
		if dst.Goal == "" {
			dst.Goal = old.Goal
		}
		if dst.Title == "" {
			dst.Title = old.Title
		}
		if old.Created > 0 && (dst.Created == 0 || old.Created < dst.Created) {
			dst.Created = old.Created
		}
		dst.Updated = now
		dst.LastN = max(dst.LastN, old.LastN)

		existingByRef := make(map[string]*childRec, len(dst.Children))
		usedN := make(map[int]bool, len(dst.Children))
		for _, c := range dst.Children {
			key := canonicalRef(c.Ref)
			if key == "" {
				key = c.Ref
			}
			existingByRef[key] = c
			usedN[c.N] = true
		}
		for _, c := range old.Children {
			key := canonicalRef(c.Ref)
			if key == newRef {
				continue
			}
			if key == "" {
				key = c.Ref
			}
			if existing := existingByRef[key]; existing != nil {
				if !c.Archived {
					existing.Archived = false
				}
				if c.Owed {
					existing.Owed = true
					existing.ReportedState = c.ReportedState
				}
				continue
			}
			if c.N <= 0 || usedN[c.N] {
				c.N = nextN(dst)
			}
			usedN[c.N] = true
			existingByRef[key] = c
			dst.Children = append(dst.Children, c)
		}

		delete(s.leads, oldRef)
		for i, k := range s.order {
			if k == oldRef {
				s.order = append(s.order[:i:i], s.order[i+1:]...)
				break
			}
		}
	}

	if oldPend, ok := s.pending[oldRef]; ok {
		delete(s.pending, oldRef)
		if dstPend := s.pending[newRef]; dstPend != nil {
			if oldPend.since > 0 && (dstPend.since == 0 || oldPend.since < dstPend.since) {
				dstPend.since = oldPend.since
			}
			for _, ref := range oldPend.refs {
				if canonicalRef(ref) != newRef && !dstPend.has(ref) {
					dstPend.refs = append(dstPend.refs, ref)
				}
			}
			for i, r := range s.pendOrder {
				if r == oldRef {
					s.pendOrder = append(s.pendOrder[:i:i], s.pendOrder[i+1:]...)
					break
				}
			}
		} else {
			var filtered []string
			for _, ref := range oldPend.refs {
				if canonicalRef(ref) != newRef {
					filtered = append(filtered, ref)
				}
			}
			if len(filtered) > 0 {
				oldPend.refs = filtered
				s.pending[newRef] = oldPend
				replaced := false
				for i, r := range s.pendOrder {
					if r == oldRef {
						s.pendOrder[i] = newRef
						replaced = true
						break
					}
				}
				if !replaced {
					s.pendOrder = append(s.pendOrder, newRef)
				}
			} else {
				for i, r := range s.pendOrder {
					if r == oldRef {
						s.pendOrder = append(s.pendOrder[:i:i], s.pendOrder[i+1:]...)
						break
					}
				}
			}
		}
	}

	delete(s.failed, oldRef)

	if note, ok := s.pendingNotes.get(oldRef); ok {
		s.pendingNotes.del(oldRef)
		if _, hasNew := s.pendingNotes.get(newRef); !hasNew {
			s.pendingNotes.set(newRef, note)
		}
	}
	if seenAt, ok := s.seenAt[oldRef]; ok {
		delete(s.seenAt, oldRef)
		if cur, hasNew := s.seenAt[newRef]; !hasNew || seenAt > cur {
			s.seenAt[newRef] = seenAt
		}
	}

	for _, h := range s.handoffs {
		if canonicalRef(h.From) == oldRef {
			h.From = newRef
		}
		if canonicalRef(h.To) == oldRef {
			h.To = newRef
		}
	}

	if strings.HasPrefix(oldRef, "herdr:") || strings.HasPrefix(newRef, "herdr:") {
		s.syncHerdrLeadMode()
	}

	s.save()

	var almaChildren []string
	if newP.Kind == "alma" && newP.ThreadID != "" {
		if cur := s.leads[newRef]; cur != nil {
			for _, c := range cur.Children {
				if cp := ParseRef(c.Ref); cp != nil && cp.Kind == "alma" && cp.ThreadID != "" && cp.ThreadID != newP.ThreadID {
					almaChildren = append(almaChildren, cp.ThreadID)
				}
			}
		}
	}
	s.mu.Unlock()

	if newP.Kind == "alma" && newP.ThreadID != "" && len(almaChildren) > 0 {
		if h := s.host(); h != nil {
			if linker, ok := h.(ChildLinker); ok {
				for _, cid := range almaChildren {
					linker.LinkLeadChild(ctx, cid, newP.ThreadID)
				}
			}
		}
	}
	if s.host() != nil {
		s.changed(oldRef, newRef)
	}
	return true
}
