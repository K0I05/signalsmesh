package geomet

// For tests outside the package.
var ParseTIFF = parseTIFF

// ValueAt is grid.at.
func ValueAt(g *grid, p Point) float64 { return g.at(p) }
