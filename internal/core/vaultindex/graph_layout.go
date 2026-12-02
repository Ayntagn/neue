package vaultindex

import "slices"

// GraphLayout uses IDs into Graph.Notes for its order and edges. The layout is
// read-only so side and floating canvases can share it.
type GraphLayout struct {
	Order []int
	Edges []GraphEdge

	byPath   map[string]int
	offsets  []int
	incident []int
}

// NoteID returns the note's layout ID, or -1 for an unknown path.
func (layout GraphLayout) NoteID(path string) int {
	if id, ok := layout.byPath[path]; ok {
		return id
	}
	return -1
}

// IncidentEdges returns the read-only indices into Edges for a note, in
// drawing order.
func (layout GraphLayout) IncidentEdges(id int) []int {
	if id < 0 || id >= len(layout.offsets)-1 {
		return nil
	}
	end := layout.offsets[id+1]
	return layout.incident[layout.offsets[id]:end:end]
}

// Layout orders nodes by link-connected components (EV-UI-202).
// scanOrder contains each note ID once in the localized Vault scan order.
func (graph *Graph) Layout(scanOrder []int) GraphLayout {
	if graph.layoutTargets == nil {
		return graph.newLayout(connectedGraphOrder(scanOrder, graph.Edges), graph.Edges)
	}

	names := make([]string, len(graph.Notes))
	for id, note := range graph.Notes {
		names[id] = graphNoteName(note.Path)
	}
	byName := make(map[string]int, len(names))
	for _, id := range scanOrder {
		byName[names[id]] = id
	}
	var scanEdges []GraphEdge
	for from, name := range names {
		for _, target := range graph.layoutTargets[name] {
			if to, resolved := byName[target.Name]; resolved && from != to {
				scanEdges = append(scanEdges, GraphEdge{From: from, To: to})
			}
		}
	}
	order := connectedGraphOrder(scanOrder, scanEdges)
	// Drawing resolves short names again in the new model order. Preserve
	// the original IDs so node clicks still open the exact note path.
	for _, id := range order {
		byName[names[id]] = id
	}
	var edges []GraphEdge
	seen := make(map[GraphEdge]struct{}, len(scanEdges))
	for _, from := range order {
		if byName[names[from]] != from {
			continue
		}
		for _, target := range graph.layoutTargets[names[from]] {
			to, resolved := byName[target.Name]
			if !resolved || from == to {
				continue
			}
			pair := GraphEdge{From: min(from, to), To: max(from, to)}
			if _, duplicate := seen[pair]; !duplicate {
				seen[pair] = struct{}{}
				edges = append(edges, GraphEdge{From: from, To: to})
			}
		}
	}
	return graph.newLayout(order, edges)
}

func (graph *Graph) newLayout(order []int, edges []GraphEdge) GraphLayout {
	layout := GraphLayout{Order: order, Edges: edges, byPath: make(map[string]int, len(graph.Notes))}
	for id := len(graph.Notes) - 1; id >= 0; id-- {
		layout.byPath[graph.Notes[id].Path] = id
	}
	if len(edges) == 0 {
		return layout
	}
	// Use cumulative row ends as write cursors. Filling backwards leaves
	// the row starts in offsets and preserves the original edge order.
	layout.offsets = make([]int, len(graph.Notes)+1)
	for _, edge := range edges {
		layout.offsets[edge.From]++
		if edge.To != edge.From {
			layout.offsets[edge.To]++
		}
	}
	for i := 1; i < len(layout.offsets); i++ {
		layout.offsets[i] += layout.offsets[i-1]
	}
	layout.incident = make([]int, layout.offsets[len(graph.Notes)])
	for i := len(edges) - 1; i >= 0; i-- {
		edge := edges[i]
		layout.offsets[edge.From]--
		layout.incident[layout.offsets[edge.From]] = i
		if edge.To != edge.From {
			layout.offsets[edge.To]--
			layout.incident[layout.offsets[edge.To]] = i
		}
	}
	return layout
}

func connectedGraphOrder(scanOrder []int, edges []GraphEdge) []int {
	if len(edges) == 0 {
		return scanOrder
	}
	neighbors := make([][]int, len(scanOrder))
	for _, edge := range edges {
		neighbors[edge.From] = append(neighbors[edge.From], edge.To)
		neighbors[edge.To] = append(neighbors[edge.To], edge.From)
	}
	rank := make([]int, len(scanOrder))
	for i, id := range scanOrder {
		rank[id] = i
	}

	visited := make([]bool, len(scanOrder))
	order := make([]int, 0, len(scanOrder))
	for _, root := range scanOrder {
		if visited[root] {
			continue
		}
		visited[root] = true
		// The newly appended portion is also the component's FIFO queue.
		front := len(order)
		order = append(order, root)
		for front < len(order) {
			adjacent := neighbors[order[front]]
			slices.SortFunc(adjacent, func(a, b int) int { return rank[a] - rank[b] })
			for _, id := range adjacent {
				if !visited[id] {
					visited[id] = true
					order = append(order, id)
				}
			}
			front++
		}
	}
	return order
}
