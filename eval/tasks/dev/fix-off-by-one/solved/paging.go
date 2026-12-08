// Package paging splits a slice into pages.
package paging

// Page returns the items of the 1-based page number page, with size items per
// page. It returns an empty slice when page is below 1, when size is below 1
// or when the page starts after the last item.
func Page(items []int, page, size int) []int {
	if page < 1 || size < 1 {
		return nil
	}
	// Compare in pages instead of multiplying, so that a huge page number
	// cannot overflow (page-1)*size.
	if page-1 > len(items)/size {
		return nil
	}
	start := (page - 1) * size
	if start >= len(items) {
		return nil
	}
	end := start + size
	if end > len(items) {
		end = len(items)
	}
	out := make([]int, end-start)
	copy(out, items[start:end])
	return out
}
