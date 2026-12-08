// Package paging splits a slice into pages.
package paging

// Page returns the items of the 1-based page number page, with size items per
// page. It returns an empty slice when page is below 1, when size is below 1
// or when the page starts after the last item.
func Page(items []int, page, size int) []int {
	if page < 1 || size < 1 {
		return nil
	}
	start := (page-1)*size + 1
	end := start + size - 1
	if start > len(items) {
		return nil
	}
	if end > len(items) {
		end = len(items)
	}
	return items[start:end]
}
