package surge

import (
	"math"

	"github.com/ROKUMATE/tomato-live/internal/platform/geo"
)

// cellDegrees is the height of a cell: about 1 km.
const cellDegrees = 0.009

// cell is a field of the grid. Every row is cut into as many cells as make them about
// as wide as they are high, so rows have different numbers of them.
type cell struct{ row, col int }

func cellAt(p geo.Point) cell { return cellIn(int(math.Floor(p.Lat/cellDegrees)), p.Lng) }

func cellIn(row int, lng float64) cell {
	n := columns(row)
	return cell{row, wrap(int(math.Floor((lng+180)/360*float64(n))), n)}
}

func columns(row int) int {
	lat := (float64(row) + 0.5) * cellDegrees * math.Pi / 180
	return max(3, int(360*math.Cos(lat)/cellDegrees)) // 3, or a cell would be its own neighbour
}

func wrap(col, n int) int { return ((col % n) + n) % n }

func (c cell) centre() geo.Point {
	return geo.Point{Lat: (float64(c.row) + 0.5) * cellDegrees, Lng: (float64(c.col)+0.5)/float64(columns(c.row))*360 - 180}
}

// around returns c and the 8 cells next to it.
func (c cell) around() (out [9]cell) {
	lng := c.centre().Lng
	for i := range out {
		row := c.row + i/3 - 1
		next := cellIn(row, lng)
		next.col = wrap(next.col+i%3-1, columns(row))
		out[i] = next
	}
	return out
}
