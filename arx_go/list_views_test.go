package main

import (
	"encoding/json"
	"regexp"
	"strings"
	"testing"
)

// listViewRow is one rows-endpoint item (a JS object literal) with the row markup, whitespace
// between tags removed, and the filter/sort text expected for it.
type listViewRow struct {
	js, html, cellText string
}

// The part, lot and unit records tabs share one view.
var scopedRecordRows = []listViewRow{
	{
		js:       `{id: 41, pnId: 5, sn: 'S<1>', snPN: 'PN', snDesc: 'd', date: '2026-02-01', type: 't', status: 'complete', formRev: 'A', formId: 3, formLabel: 'F<1>'}`,
		html:     `<tr><td data-col="col-sn"><a href="/records/41" class="fw-semibold">S&lt;1&gt;</a></td><td data-col="col-pn"><a href="/part/5">PN</a></td><td data-col="col-desc">d</td><td data-col="col-date" class="text-nowrap">2026-02-01</td><td data-col="col-type">t</td><td data-col="col-status" class="text-center"><span class="badge bg-secondary"><i class="bi bi-check2-circle"></i> Complete</span></td><td data-col="col-form-rev" class="text-center">A</td><td data-col="col-form"><a href="/forms/3/records">F&lt;1&gt;</a></td></tr>`,
		cellText: `["S<1>","PN","d","2026-02-01","t","complete","A","F<1>"]`,
	},
	{
		js:       `{id: 42, pnId: 0, sn: 'S2', snPN: 'P<N', snDesc: '', date: '', type: '', status: 'wip', formRev: '', formId: 4, formLabel: ''}`,
		html:     `<tr><td data-col="col-sn"><a href="/records/42" class="fw-semibold">S2</a></td><td data-col="col-pn">P&lt;N</td><td data-col="col-desc"></td><td data-col="col-date" class="text-nowrap"></td><td data-col="col-type"></td><td data-col="col-status" class="text-center"><span class="badge bg-info text-dark">WIP</span></td><td data-col="col-form-rev" class="text-center"></td><td data-col="col-form"><a href="/forms/4/records"></a></td></tr>`,
		cellText: `["S2","P<N","","","","wip","",""]`,
	},
}

// The two or three rows per URL take opposite sides of each conditional in the builder.
var listViewCases = []struct {
	url  string
	rows []listViewRow
}{
	{"/api/parts/rows", []listViewRow{
		{
			js:       `{id: 5, pn: 'P<1>', rev: 'A', description: 'D "q"', detail: 'dt', reqBy: 'rb', date: '2026-01-02', cat: 'c', modified: '2026-01-03', attach: 2, poLines: 3, usedIn: 4, active: true, belowMin: false}`,
			html:     `<tr><td data-col="col-pn"><a href="/part/5" class="part-number-link" data-popout-url="/popout/part/5/where-used">P&lt;1&gt;</a></td><td data-col="col-rev">A</td><td data-col="col-title">D &quot;q&quot;</td><td data-col="col-detail">dt</td><td data-col="col-reqby">rb</td><td data-col="col-date">2026-01-02</td><td data-col="col-cat">c</td><td data-col="col-modified">2026-01-03</td><td data-col="col-attach" class="text-end">2</td><td data-col="col-polines" class="text-end">3</td><td data-col="col-usedin" class="text-end">4</td></tr>`,
			cellText: `["P<1>","A","D \"q\"","dt","rb","2026-01-02","c","2026-01-03","2","3","4"]`,
		},
		{
			js:       `{id: 6, pn: 'P2', rev: '', description: '', detail: '', reqBy: '', date: '', cat: '', modified: '', attach: 0, poLines: 0, usedIn: 0, active: false, belowMin: true}`,
			html:     `<tr class="row-inactive"><td data-col="col-pn"><a href="/part/6" class="part-number-link" data-popout-url="/popout/part/6/where-used">P2</a> <span class="badge bg-secondary ms-1">Inactive</span> <span class="badge bg-warning text-dark ms-1" title="Stock on hand is below the reorder minimum" data-popout-url="/popout/part/6/below-min">Below Min</span></td><td data-col="col-rev"></td><td data-col="col-title"></td><td data-col="col-detail"></td><td data-col="col-reqby"></td><td data-col="col-date">N/A</td><td data-col="col-cat"></td><td data-col="col-modified">N/A</td><td data-col="col-attach" class="text-end">0</td><td data-col="col-polines" class="text-end">0</td><td data-col="col-usedin" class="text-end">0</td></tr>`,
			cellText: `["P2","","","","","","","","0","0","0"]`,
		},
	}},
	{"/api/suppliers/rows", []listViewRow{
		{
			js:       `{id: 4, name: 'A&B', active: true, country: 'US', links: 2, pos: 3, contact: 'Jo', code: 'AB'}`,
			html:     `<tr><td><a href="/supplier/4" class="part-number-link" data-popout-url="/popout/supplier/4">A&amp;B</a></td><td>Active</td><td>US</td><td>2</td><td>3</td><td>Jo</td><td>AB</td></tr>`,
			cellText: `["A&B","active","US","2","3","Jo","AB"]`,
		},
		{
			js:       `{id: 5, name: 'Z', active: false, country: '', links: 0, pos: 0, contact: '', code: ''}`,
			html:     `<tr class="row-inactive"><td><a href="/supplier/5" class="part-number-link" data-popout-url="/popout/supplier/5">Z</a></td><td>Inactive</td><td></td><td>0</td><td>0</td><td></td><td></td></tr>`,
			cellText: `["Z","inactive","","0","0","",""]`,
		},
	}},
	{"/api/lots/rows", []listViewRow{
		{
			js:       `{id: 7, partId: 5, lot: 'L<7>', vendorLot: 'V1', lotDesc: 'ld', pn: 'PN', partDesc: 'pd', notes: 'n "q"', created: '2026-05-01', active: true}`,
			html:     `<tr><td><a href="/part/5/lots/7" data-popout-url="/popout/part/5/lots/7/consumers">L&lt;7&gt;</a></td><td>V1</td><td>ld</td><td><a href="/part/5" data-popout-url="/popout/part/5/where-used">PN</a></td><td>pd</td><td><span class="text-truncate d-inline-block" style="max-width:280px;" title="n &quot;q&quot;">n &quot;q&quot;</span></td><td>2026-05-01</td><td><span class="badge bg-success">Active</span></td></tr>`,
			cellText: `["L<7>","V1","ld","PN","pd","n \"q\"","2026-05-01","active"]`,
		},
		{
			js:       `{id: 8, partId: 5, lot: 'L8', vendorLot: '', lotDesc: '', pn: 'PN', partDesc: '', notes: '', created: '', active: false}`,
			html:     `<tr><td><a href="/part/5/lots/8" data-popout-url="/popout/part/5/lots/8/consumers">L8</a></td><td><span class="text-muted">&mdash;</span></td><td><span class="text-muted">&mdash;</span></td><td><a href="/part/5" data-popout-url="/popout/part/5/where-used">PN</a></td><td><span class="text-muted">&mdash;</span></td><td><span class="text-muted">&mdash;</span></td><td></td><td><span class="badge bg-secondary">Inactive</span></td></tr>`,
			cellText: `["L8","","","PN","","","","inactive"]`,
		},
	}},
	{"/api/units/rows", []listViewRow{
		{
			js:       `{id: 9, partId: 5, lotId: 7, sn: 'SN<9>', pn: 'PN', partDesc: 'pd', lot: 'L7', created: '2026-05-02', active: true}`,
			html:     `<tr><td><a href="/part/5/units/9" data-popout-url="/popout/unit/9">SN&lt;9&gt;</a></td><td><a href="/part/5" data-popout-url="/popout/part/5/where-used">PN</a></td><td>pd</td><td><a href="/part/5/lots/7" data-popout-url="/popout/part/5/lots/7/consumers">L7</a></td><td>2026-05-02</td><td><span class="badge bg-success">Active</span></td></tr>`,
			cellText: `["SN<9>","PN","pd","L7","2026-05-02","active"]`,
		},
		{
			js:       `{id: 10, partId: 5, lotId: 0, sn: 'SN10', pn: 'PN', partDesc: '', lot: '', created: '', active: false}`,
			html:     `<tr><td><a href="/part/5/units/10" data-popout-url="/popout/unit/10">SN10</a></td><td><a href="/part/5" data-popout-url="/popout/part/5/where-used">PN</a></td><td><span class="text-muted">&mdash;</span></td><td><span class="text-muted">&mdash;</span></td><td></td><td><span class="badge bg-secondary">Scrapped</span></td></tr>`,
			cellText: `["SN10","PN","","","","scrapped"]`,
		},
	}},
	{"/api/builds/rows", []listViewRow{
		{
			js:       `{id: 8201, partId: 5, outLotId: 7, pn: 'PN', partDesc: 'pd', qty: '2', date: '2026-05-03', lot: 'L7', note: 'n'}`,
			html:     `<tr><td><a data-popout-url="/popout/build/8201" href="/part/5/lots/7">8201</a></td><td><a href="/part/5" data-popout-url="/popout/part/5/where-used">PN</a></td><td>pd</td><td>2</td><td>2026-05-03</td><td><a href="/part/5/lots/7" data-popout-url="/popout/part/5/lots/7/consumers">L7</a></td><td><span class="text-truncate d-inline-block" style="max-width:280px;" title="n">n</span></td></tr>`,
			cellText: `["8201","PN","pd","2","2026-05-03","L7","n"]`,
		},
		{
			js:       `{id: 8202, partId: 5, outLotId: 0, pn: 'PN', partDesc: '', qty: '1', date: '', lot: '', note: ''}`,
			html:     `<tr><td><a data-popout-url="/popout/build/8202" href="/part/5/build">8202</a></td><td><a href="/part/5" data-popout-url="/popout/part/5/where-used">PN</a></td><td><span class="text-muted">&mdash;</span></td><td>1</td><td></td><td><span class="text-muted">&mdash;</span></td><td><span class="text-muted">&mdash;</span></td></tr>`,
			cellText: `["8202","PN","","1","","",""]`,
		},
	}},
	{"/api/forms/rows", []listViewRow{
		{
			js:       `{id: 2, pn: 'F<1>', desc: 'd', rev: 'B', locked: true}`,
			html:     `<tr><td><a href="/forms/2/records" class="fw-semibold">F&lt;1&gt;</a></td><td>d</td><td class="text-center">Rev B</td><td class="text-center"><span class="badge bg-secondary"><i class="bi bi-lock-fill"></i> Locked</span></td></tr>`,
			cellText: `["F<1>","d","Rev B","locked"]`,
		},
		{
			js:       `{id: 3, pn: 'F2', desc: '', rev: '', locked: false}`,
			html:     `<tr><td><a href="/forms/3/records" class="fw-semibold">F2</a></td><td></td><td class="text-center">Draft</td><td class="text-center"><span class="badge bg-success">Active</span></td></tr>`,
			cellText: `["F2","","Draft","active"]`,
		},
	}},
	{"/api/contacts/rows", []listViewRow{
		{
			js:       `{id: 11, suid: 4, supplier: 'S&Co', name: 'N', email: 'e@x', country: 'US', state: 'WA', city: 'C', phone: '1', web: 'w', modified: '2026-01-01', notes: 'nt', active: true}`,
			html:     `<tr><td><a href="/supplier/4" class="part-number-link">S&amp;Co</a></td><td><a href="/contact/11" class="part-number-link" data-popout-url="/popout/contact/11">N</a></td><td>e@x</td><td>US</td><td>WA</td><td>C</td><td>1</td><td>w</td><td>2026-01-01</td><td>nt</td><td>Yes</td></tr>`,
			cellText: `["S&Co","N","e@x","US","WA","C","1","w","2026-01-01","nt","yes"]`,
		},
		{
			js:       `{id: 12, suid: 0, supplier: '', name: 'M', email: '', country: '', state: '', city: '', phone: '', web: '', modified: '', notes: '', active: false}`,
			html:     `<tr><td></td><td><a href="/contact/12" class="part-number-link" data-popout-url="/popout/contact/12">M</a></td><td></td><td></td><td></td><td></td><td></td><td></td><td>N/A</td><td></td><td>No</td></tr>`,
			cellText: `["","M","","","","","","","","","no"]`,
		},
	}},
	{"/api/pos/rows", []listViewRow{
		{
			js:       `{num: 'PO 1', status: 'open', sid: 4, supplier: 'Acme', ordered: '2026-01-01', closed: '2026-01-05', orderer: 'o', cost: 3}`,
			html:     `<tr><td><a href="/po/PO 1" class="part-number-link" data-popout-url="/popout/po/PO%201">PO 1</a></td><td><span class="badge bg-info text-dark">Open</span></td><td><a href="/supplier/4" class="part-number-link">Acme</a></td><td>2026-01-01</td><td>2026-01-05</td><td>o</td><td style="text-align:right;">$3.00</td></tr>`,
			cellText: `["PO 1","open","Acme","2026-01-01","2026-01-05","o","3"]`,
		},
		{
			js:       `{num: '1002', status: 'odd<', sid: null, supplier: 'X', ordered: '', closed: '', orderer: '', cost: 1.239}`,
			html:     `<tr><td><a href="/po/1002" class="part-number-link" data-popout-url="/popout/po/1002">1002</a></td><td><span class="badge bg-secondary">odd&lt;</span></td><td>X</td><td>—</td><td>—</td><td></td><td style="text-align:right;">$1.24</td></tr>`,
			cellText: `["1002","odd<","X","","","","1.239"]`,
		},
	}},
	{"/api/rfqs/rows", []listViewRow{
		{
			js:       `{gid: 3, num: 'R<1>', status: 'awarded', quotes: [{}, {}], vendors: 'A, B', requested: '2026-01-01', cost: '$3.00'}`,
			html:     `<tr data-gid="3"><td><button type="button" class="bom-expand-toggle" data-gid="3" aria-expanded="false" aria-label="Show quotes">&#9656;</button> <a href="/rfq/3/compare" class="part-number-link">R&lt;1&gt;</a></td><td><span class="badge bg-success">Awarded</span></td><td>2</td><td>A, B</td><td>2026-01-01</td><td style="text-align:right;">$3.00</td></tr>`,
			cellText: `["R<1>","awarded","2","A, B","2026-01-01","$3.00"]`,
		},
		{
			js:       `{gid: 4, num: 'R2', status: 'odd<', quotes: [], vendors: '', requested: '', cost: ''}`,
			html:     `<tr data-gid="4"><td><button type="button" class="bom-expand-toggle" data-gid="4" aria-expanded="false" aria-label="Show quotes">&#9656;</button> <a href="/rfq/4/compare" class="part-number-link">R2</a></td><td>odd&lt;</td><td>0</td><td></td><td>—</td><td style="text-align:right;"></td></tr>`,
			cellText: `["R2","odd<","0","","",""]`,
		},
	}},
	{"/api/supplier/7/po-lines/rows", []listViewRow{
		{
			js:       `{po: '1001', status: 'draft', ordered: '2026-01-01', closed: '2026-01-02', line: 2, partId: 5, pn: 'PN-1', vendorPn: 'V-1', desc: 'D', qty: 5, cost: 1.25}`,
			html:     `<tr><td><a href="/po/1001" class="part-number-link" data-popout-url="/popout/po/1001">1001</a></td><td>2</td><td><a href="/part/5" class="part-number-link" data-popout-url="/popout/part/5/where-used">PN-1</a></td><td>V-1</td><td>D</td><td class="text-end">5.00</td><td class="text-end">$1.2500</td><td>2026-01-01</td><td>2026-01-02</td><td><span class="badge bg-secondary">Draft</span></td></tr>`,
			cellText: `["1001","2","PN-1","V-1","D","5.00","1.2500","2026-01-01","2026-01-02","draft"]`,
		},
		{
			js:       `{po: '1002', status: 'odd<', ordered: '', closed: '', line: 1, partId: null, pn: 'PN<2>', vendorPn: '', desc: '', qty: 0.5, cost: 0}`,
			html:     `<tr><td><a href="/po/1002" class="part-number-link" data-popout-url="/popout/po/1002">1002</a></td><td>1</td><td>PN&lt;2&gt;</td><td></td><td></td><td class="text-end">0.50</td><td class="text-end">$0.0000</td><td>—</td><td>—</td><td><span class="badge bg-secondary">odd&lt;</span></td></tr>`,
			cellText: `["1002","1","PN<2>","","","0.50","0.0000","","","odd<"]`,
		},
	}},
	{"/api/forms/3/records/rows", []listViewRow{
		{
			js:       `{id: 21, pnId: 5, sn: 'S<1>', snPN: 'PN', snDesc: 'd', date: '2026-02-01', type: 't', status: 'approved', formRev: 'A'}`,
			html:     `<tr><td data-col="col-select"><input type="checkbox" class="row-select" value="21"></td><td data-col="col-sn"><a href="/records/21" class="fw-semibold">S&lt;1&gt;</a></td><td data-col="col-pn"><a href="/part/5">PN</a></td><td data-col="col-desc">d</td><td data-col="col-date" class="text-nowrap">2026-02-01</td><td data-col="col-type">t</td><td data-col="col-status" class="text-center"><span class="badge bg-success"><i class="bi bi-patch-check-fill"></i> Approved</span></td><td data-col="col-form-rev" class="text-center">A</td></tr>`,
			cellText: `["","S<1>","PN","d","2026-02-01","t","approved","A"]`,
		},
		{
			js:       `{id: 22, pnId: 0, sn: 'S2', snPN: 'P<N', snDesc: '', date: '', type: '', status: 'odd', formRev: ''}`,
			html:     `<tr><td data-col="col-select"><input type="checkbox" class="row-select" value="22"></td><td data-col="col-sn"><a href="/records/22" class="fw-semibold">S2</a></td><td data-col="col-pn">P&lt;N</td><td data-col="col-desc"></td><td data-col="col-date" class="text-nowrap"></td><td data-col="col-type"></td><td data-col="col-status" class="text-center"></td><td data-col="col-form-rev" class="text-center"></td></tr>`,
			cellText: `["","S2","P<N","","","","odd",""]`,
		},
	}},
	{"/api/part/5/records/rows", scopedRecordRows},
	{"/api/part/5/lots/7/records/rows", scopedRecordRows},
	{"/api/part/5/units/9/records/rows", scopedRecordRows},
	{"/api/forms/3/tests/4/report/rows", []listViewRow{
		{
			js:       `{id: 31, pnId: 5, sn: 'S1', snPN: 'PN', date: '2026-02-01', resultDate: '2026-02-02', result: '1<2', pf: 'PASS', comment: 'c'}`,
			html:     `<tr><td data-col="col-sn"><a href="/records/31">S1</a></td><td data-col="col-pn"><a href="/part/5">PN</a></td><td data-col="col-record-date" class="text-nowrap">2026-02-01</td><td data-col="col-result-date" class="text-nowrap small text-muted">2026-02-02</td><td data-col="col-result" class="text-center font-monospace">1&lt;2</td><td data-col="col-pf" class="text-center"><span class="badge bg-success">PASS</span></td><td data-col="col-comment">c</td></tr>`,
			cellText: `["S1","PN","2026-02-01","2026-02-02","1<2","PASS","c"]`,
		},
		{
			js:       `{id: 32, pnId: 0, sn: 'S2', snPN: 'P<N', date: '', resultDate: '', result: '', pf: 'FAIL', comment: ''}`,
			html:     `<tr><td data-col="col-sn"><a href="/records/32">S2</a></td><td data-col="col-pn">P&lt;N</td><td data-col="col-record-date" class="text-nowrap"></td><td data-col="col-result-date" class="text-nowrap small text-muted"></td><td data-col="col-result" class="text-center font-monospace"></td><td data-col="col-pf" class="text-center"><span class="badge bg-danger">FAIL</span></td><td data-col="col-comment"></td></tr>`,
			cellText: `["S2","P<N","","","","FAIL",""]`,
		},
		{
			js:       `{id: 33, pnId: 0, sn: 'S3', snPN: '', date: '', resultDate: '', result: '', pf: '', comment: ''}`,
			html:     `<tr><td data-col="col-sn"><a href="/records/33">S3</a></td><td data-col="col-pn"></td><td data-col="col-record-date" class="text-nowrap"></td><td data-col="col-result-date" class="text-nowrap small text-muted"></td><td data-col="col-result" class="text-center font-monospace"></td><td data-col="col-pf" class="text-center"><span class="badge bg-secondary">—</span></td><td data-col="col-comment"></td></tr>`,
			cellText: `["S3","","","","","",""]`,
		},
	}},
}

// listViewsJS returns app.js + the top of list.js (everything before the filter functions),
// with the browser globals it touches stubbed.
func listViewsJS(t *testing.T, src string) string {
	t.Helper()
	end := strings.Index(src, "\nfunction compileGlob(")
	if end < 0 {
		t.Fatal("compileGlob not found")
	}
	return "const window = {}, document = {addEventListener(){}, querySelector: () => null, querySelectorAll: () => []};\n" + src[:end] + "\n"
}

// Row markup and filter/sort text for every rows endpoint (#582).
func TestListViews_RowsAndCellText(t *testing.T) {
	for _, tc := range listViewCases {
		t.Run(tc.url, func(t *testing.T) {
			url, _ := json.Marshal(tc.url)
			var rows []string
			for _, r := range tc.rows {
				rows = append(rows, r.js)
			}
			out := runAppJS(t, func(src string) string {
				return listViewsJS(t, src) + `
const c = resolveRowConfig(` + string(url) + `);
console.log(JSON.stringify(!c ? [] : [` + strings.Join(rows, ",") + `].map(r =>
    [c.build(r).replace(/>\s*\n\s*</g, '><').trim(), JSON.stringify(c.cellText(r))])));
`
			})
			var got [][2]string
			if err := json.Unmarshal([]byte(out), &got); err != nil {
				t.Fatalf("bad node output %q: %v", out, err)
			}
			if len(got) != len(tc.rows) {
				t.Fatalf("got %d rows, want %d", len(got), len(tc.rows))
			}
			for i, want := range tc.rows {
				if got[i][0] != want.html {
					t.Errorf("row %d html:\n got %s\nwant %s", i, got[i][0], want.html)
				}
				if got[i][1] != want.cellText {
					t.Errorf("row %d cellText:\n got %s\nwant %s", i, got[i][1], want.cellText)
				}
			}
		})
	}
}

// Every URL above resolves to exactly one view and every view has a URL above, so a new view
// without a case fails, and so do overlapping patterns.
func TestListViews_EachURLMatchesOneView(t *testing.T) {
	var urls []string
	for _, tc := range listViewCases {
		urls = append(urls, tc.url)
	}
	in, _ := json.Marshal(urls)
	out := runAppJS(t, func(src string) string {
		return listViewsJS(t, src) + `
const urls = ` + string(in) + `;
const bad = urls.filter(u => LIST_VIEWS.filter(v => v.match.test(u)).length !== 1)
    .concat(LIST_VIEWS.filter(v => !urls.some(u => v.match.test(u))).map(v => 'no case for ' + v.match));
console.log(bad.join(', ') || 'ok');
`
	})
	if out != "ok" {
		t.Errorf("URL/view mismatch: %s", out)
	}
}

func TestListViews_UnknownURL(t *testing.T) {
	got := runAppJS(t, func(src string) string {
		return listViewsJS(t, src) + `console.log(resolveRowConfig('/api/nope/rows') ? 'found' : 'none');`
	})
	if got != "none" {
		t.Errorf("unknown URL resolved to a view")
	}
}

// The PO status badge exists in list.js and in the po_status_badge partial; keep them equal.
func TestPOStatusBadgesMatchPartial(t *testing.T) {
	tmpls, err := parseTemplates(templatesFS)
	if err != nil {
		t.Fatal(err)
	}
	tm := tmpls["layout:pos/po_detail.html"]
	if tm == nil {
		t.Fatal("pos/po_detail.html not parsed")
	}
	partial := func(code string) string {
		return strings.TrimSpace(renderToString(t, tm, "po_status_badge", code))
	}

	const unknown = "zzz"
	out := runAppJS(t, func(src string) string {
		return listViewsJS(t, src) + `
const row = {num: '1', po: '1', status: '` + unknown + `', supplier: '', pn: '', vendorPn: '', desc: '', orderer: '', qty: 0, cost: 0};
console.log(JSON.stringify({
    badges: PO_STATUS_BADGES,
    fallbacks: ['/api/pos/rows', '/api/supplier/7/po-lines/rows'].map(u => resolveRowConfig(u).build(row)),
}));
`
	})
	var got struct {
		Badges    map[string]string
		Fallbacks []string
	}
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatalf("bad node output %q: %v", out, err)
	}

	src := readTemplate(t, "templates/shared/partials.html")
	start := strings.Index(src, `{{define "po_status_badge"}}`)
	if start < 0 {
		t.Fatal("po_status_badge define not found")
	}
	def, _, _ := strings.Cut(src[start:], "{{else}}<span")
	codes := map[string]bool{}
	for _, m := range regexp.MustCompile(`eq \. "(\w+)"`).FindAllStringSubmatch(def, -1) {
		codes[m[1]] = true
	}
	if len(codes) != len(got.Badges) {
		t.Errorf("partial has %d status codes, PO_STATUS_BADGES has %d", len(codes), len(got.Badges))
	}
	for code := range codes {
		if got.Badges[code] != partial(code) {
			t.Errorf("%s: list.js %q, partial %q", code, got.Badges[code], partial(code))
		}
	}
	for i, row := range got.Fallbacks {
		if want := "<td>" + partial(unknown) + "</td>"; !strings.Contains(row, want) {
			t.Errorf("fallback %d: row lacks %s: %s", i, want, row)
		}
	}
}
