package ntcip

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
)

// Fonts and graphics on a sign: rows of tables that are written in steps,
// with a state in version 2 of NTCIP 1203. Version 1 has fonts without the
// states, and no graphics.
const (
	charHeightPixels = dms + ".2.1.0"
	charWidthPixels  = dms + ".2.2.0"
	signHeightPixels = dms + ".2.3.0"
	signWidthPixels  = dms + ".2.4.0"

	numFonts     = dms + ".3.1.0"
	fontRow      = dms + ".3.2.1" // fontEntry: index
	maxFontChars = dms + ".3.3.0"
	charRow      = dms + ".3.4.1" // characterEntry: font index, character

	colorScheme = dms + ".4.11.0"

	maxGraphics      = dms + ".10.1.0"
	maxGraphicSize   = dms + ".10.3.0"
	graphicBlockSize = dms + ".10.5.0"
	graphicRow       = dms + ".10.6.1" // dmsGraphicEntry: index
	graphicBlock     = dms + ".10.7.1.3"
)

// States of a font or graphic, and requests for them.
const (
	fileNotUsed    = 1
	fileModifying  = 2
	fileReady      = 4
	fileInUse      = 5
	filePermanent  = 6
	fileModifyReq  = 7
	fileReadyReq   = 8
	fileNotUsedReq = 9
	fileUnmanaged  = 11
)

// fileTable is the table of fonts or that of graphics.
type fileTable struct {
	what                 string
	count, row           string
	number, name, height int // columns
	width, id, status    int // 0 for none
}

var (
	fontTable = fileTable{what: "font", count: numFonts, row: fontRow, number: 2, name: 3, height: 4, id: 7, status: 8}
	// The width follows the height in the table of graphics.
	graphicTable = fileTable{what: "graphic", count: maxGraphics, row: graphicRow, number: 2, name: 3, height: 4, width: 5, id: 7, status: 10}
)

func (t *fileTable) at(column, index int) string {
	return fmt.Sprintf("%s.%d.%d", t.row, column, index)
}

// SignFile is a font or graphic that a sign holds.
type SignFile struct {
	Number        int
	Name          string
	Width, Height int  // a font has no width
	Permanent     bool // part of the sign, can't be replaced
	index, status int
	id            int64
}

func (f SignFile) String() string {
	s := fmt.Sprint(f.Number)
	if f.Name != "" {
		s += " " + f.Name
	}
	size := fmt.Sprintf("%d high", f.Height)
	if f.Width > 0 {
		size = fmt.Sprintf("%d x %d", f.Width, f.Height)
	}
	if f.Permanent {
		size += ", built in"
	}
	return fmt.Sprintf("%s (%s)", s, size)
}

// used reports whether the row holds something. A version 1 sign says so
// only with the height.
func (f SignFile) used() bool { return f.status != fileNotUsed && f.Height > 0 }

// files reads a table: all its rows, the unused ones too.
func (c *Client) files(t *fileTable) ([]SignFile, error) {
	v, err := c.get(t.count)
	if err != nil {
		return nil, err
	}
	n, _ := v.num(t.count)
	n = min(n, 255)
	var oids []string
	columns := []int{t.number, t.name, t.height, t.id, t.status}
	if t.width > 0 {
		columns = append(columns, t.width)
	}
	// What the first row lacks, such as the states in version 1, the others
	// do too.
	for i := 1; i <= int(n); i++ {
		for _, col := range columns {
			oids = append(oids, t.at(col, i))
		}
		if i == 1 {
			if v, err = c.get(oids...); err != nil {
				return nil, err
			}
			columns = slices.DeleteFunc(columns, func(col int) bool { return v[t.at(col, 1)] == nil })
		}
	}
	if v, err = c.get(oids...); err != nil {
		return nil, err
	}
	out := make([]SignFile, 0, n)
	for i := 1; i <= int(n); i++ {
		num := func(col int) int { x, _ := v.num(t.at(col, i)); return int(x) }
		name, _ := v.bytes(t.at(t.name, i))
		f := SignFile{index: i, Number: num(t.number), Name: decodeText(name), Height: num(t.height), status: num(t.status), id: int64(num(t.id))}
		if t.width > 0 {
			f.Width = num(t.width)
		}
		f.Permanent = f.status == filePermanent
		out = append(out, f)
	}
	return out, nil
}

// Fonts lists the fonts a sign holds, and Graphics its graphics. A sign
// without either gives an empty list.
func (c *Client) Fonts() ([]SignFile, error)    { return c.usedFiles(&fontTable) }
func (c *Client) Graphics() ([]SignFile, error) { return c.usedFiles(&graphicTable) }

func (c *Client) usedFiles(t *fileTable) ([]SignFile, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	all, err := c.files(t)
	return slices.DeleteFunc(all, func(f SignFile) bool { return !f.used() }), err
}

// pick finds the row to write a font or graphic with a number to: the one
// that has it, or one that is free. same is its checksum when it is there
// already.
func (c *Client) pick(t *fileTable, number int, same int64) (row SignFile, there bool, err error) {
	rows, err := c.files(t)
	if err != nil {
		return row, false, err
	}
	if len(rows) == 0 {
		if t == &graphicTable {
			return row, false, errors.New("this sign has no graphics; they need version 2 of NTCIP 1203 and a full matrix")
		}
		return row, false, errors.New("this sign has no table of fonts")
	}
	at := slices.IndexFunc(rows, func(f SignFile) bool { return f.Number == number })
	if at < 0 {
		if at = slices.IndexFunc(rows, func(f SignFile) bool { return !f.used() && !f.Permanent }); at < 0 {
			var have []string
			for _, f := range rows {
				if !f.Permanent {
					have = append(have, f.String())
				}
			}
			return row, false, fmt.Errorf("the sign has no room for another %s; replace or delete one of these: %s", t.what, strings.Join(have, ", "))
		}
		return rows[at], false, nil
	}
	row = rows[at]
	if row.used() && row.id == same && slices.Contains([]int{fileReady, fileInUse, filePermanent}, row.status) {
		return row, true, nil
	}
	return row, false, t.changeable(row)
}

func (t *fileTable) changeable(f SignFile) error {
	switch f.status {
	case filePermanent:
		return fmt.Errorf("%s %d is part of the sign and can't be changed; use another number", t.what, f.Number)
	case fileInUse:
		return fmt.Errorf("the message on the sign uses %s %d; show another one first", t.what, f.Number)
	}
	return nil
}

// modify makes a row writable. A sign of version 1 has no states: there
// the rows always are.
func (c *Client) modify(t *fileTable, row SignFile) error {
	if row.status == 0 {
		return nil
	}
	status := t.at(t.status, row.index)
	if err := c.requestState(status, fileModifyReq, fileModifying); err != nil {
		return fmt.Errorf("could not start changing the %s: %w", t.what, c.underLocalControl(err))
	}
	if _, err := c.await(status, 10*time.Second, fileModifying); err != nil {
		return fmt.Errorf("could not start changing the %s: %w", t.what, err)
	}
	return nil
}

// finish makes a row ready for use and returns the checksum the sign gives
// it.
func (c *Client) finish(t *fileTable, row SignFile) (int64, error) {
	if row.status != 0 {
		status := t.at(t.status, row.index)
		if err := c.requestState(status, fileReadyReq, 3, fileReady, fileInUse); err != nil {
			return 0, fmt.Errorf("the sign did not accept the %s: %w", t.what, err)
		}
		if _, err := c.await(status, 30*time.Second, fileReady, fileInUse); err != nil {
			return 0, fmt.Errorf("the sign did not finish checking the %s: %w", t.what, err)
		}
	}
	id := t.at(t.id, row.index)
	v, err := c.get(id)
	if err != nil {
		return 0, err
	}
	n, ok := v.num(id)
	if !ok {
		return -1, nil
	}
	return n, nil
}

// abandon clears a row that could not be written in full, as far as the
// sign lets it, so that nobody uses it.
func (c *Client) abandon(t *fileTable, row SignFile) {
	if row.status != 0 {
		c.set(t.at(t.status, row.index), fileNotUsedReq)
	} else if t == &fontTable {
		c.set(t.at(t.height, row.index), 0)
	}
}

// remove deletes a font or graphic. One that isn't there is fine.
func (c *Client) remove(t *fileTable, number int) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.filesAt = time.Time{}
	rows, err := c.files(t)
	if err != nil {
		return err
	}
	at := slices.IndexFunc(rows, func(f SignFile) bool { return f.Number == number && f.used() })
	if at < 0 {
		return nil
	}
	row := rows[at]
	if err := t.changeable(row); err != nil {
		return err
	}
	if t == &fontTable {
		// Without a height it holds no characters either.
		if err := c.modify(t, row); err != nil {
			return err
		}
		if err := c.set(t.at(t.height, row.index), 0); err != nil {
			return fmt.Errorf("could not delete the font: %w", c.underLocalControl(err))
		}
	}
	if row.status == 0 {
		return nil
	}
	if err := c.requestState(t.at(t.status, row.index), fileNotUsedReq, fileNotUsed); err != nil {
		return fmt.Errorf("could not delete the %s: %w", t.what, c.underLocalControl(err))
	}
	return nil
}

// write sets the objects of one step, and names the part when the sign
// refuses it.
func (c *Client) write(part string, objects ...object) error {
	if err := c.setAll(objects...); err != nil {
		return fmt.Errorf("the sign did not take the %s: %w", part, c.underLocalControl(err))
	}
	return nil
}
