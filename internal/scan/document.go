package scan

import "slices"

// Document is the pages that are scanned, with undo.
type Document struct {
	state
	undo, redo []state
}

type state struct {
	pages   []*Page
	current int
}

func (d *Document) Len() int       { return len(d.pages) }
func (d *Document) Index() int     { return d.current }
func (d *Document) Pages() []*Page { return d.pages }

// Current is the page that is shown, nil when there are none.
func (d *Document) Current() *Page {
	if len(d.pages) == 0 {
		return nil
	}
	return d.pages[d.current]
}

// Select shows another page.
func (d *Document) Select(i int) { d.current = max(0, min(i, len(d.pages)-1)) }

// set changes the document, so that it can be undone.
func (d *Document) set(pages []*Page, current int) {
	d.undo, d.redo = append(d.undo, d.state), nil
	d.pages = pages
	d.Select(current)
}

// Add puts a page behind the last one and shows it.
func (d *Document) Add(p *Page) {
	d.set(append(d.pages[:len(d.pages):len(d.pages)], p), len(d.pages))
}

// Replace puts another page in the place of the one that is shown.
func (d *Document) Replace(p *Page) bool {
	if p == nil || len(d.pages) == 0 || p == d.Current() {
		return false
	}
	pages := append([]*Page(nil), d.pages...)
	pages[d.current] = p
	d.set(pages, d.current)
	return true
}

// Delete takes the page that is shown away.
func (d *Document) Delete() bool {
	if len(d.pages) == 0 {
		return false
	}
	pages := append([]*Page(nil), d.pages[:d.current]...)
	d.set(append(pages, d.pages[d.current+1:]...), d.current)
	return true
}

// Move moves the page that is shown up or down a number of places. The pages
// that it passes move one place the other way.
func (d *Document) Move(by int) bool {
	to := d.current + by
	if len(d.pages) == 0 || by == 0 || to < 0 || to >= len(d.pages) {
		return false
	}
	pages := slices.Delete(slices.Clone(d.pages), d.current, d.current+1)
	d.set(slices.Insert(pages, to, d.Current()), to)
	return true
}

func (d *Document) CanUndo() bool { return len(d.undo) > 0 }
func (d *Document) CanRedo() bool { return len(d.redo) > 0 }

// Undo takes the last change back, Redo does it again.
func (d *Document) Undo() bool { return d.step(&d.undo, &d.redo) }
func (d *Document) Redo() bool { return d.step(&d.redo, &d.undo) }

func (d *Document) step(from, to *[]state) bool {
	n := len(*from)
	if n == 0 {
		return false
	}
	*to = append(*to, d.state)
	d.state = (*from)[n-1]
	*from = (*from)[:n-1]
	return true
}
