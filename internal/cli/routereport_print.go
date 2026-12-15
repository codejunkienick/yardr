package cli

import (
	"fmt"
	"io"
	"strconv"
	"strings"
)

// printRouteReport prints the report as text: the cells, the best and now
// lines, and BY HARNESS and CREW; o says which splits add a column.
func printRouteReport(w io.Writer, rep *routeReport, o routeReportOpts) {
	if rep.From == nil {
		fmt.Fprintln(w, "the event log holds no events")
		return
	}
	fmt.Fprintf(w, "events since %s\n", rep.From.Local().Format("2006-01-02 15:04"))
	rows := make([][]string, len(rep.Rows))
	for i, r := range rep.Rows {
		wait, median := "-", "-"
		if r.MedianWait != nil {
			wait = *r.MedianWait
		}
		if r.MedianBuild != nil {
			median = *r.MedianBuild
		}
		perBead := "-"
		if r.TokensPerBead != nil {
			perBead = shortTokens(*r.TokensPerBead)
		}
		row := []string{r.Group}
		if o.byDepot {
			row = append(row, r.Depot)
		}
		if o.byModel {
			row = append(row, r.Model)
		}
		row = append(row, r.Originator, r.Label, strconv.Itoa(r.Beads),
			strconv.FormatFloat(r.SentBack, 'f', 1, 64),
			strconv.Itoa(r.AtLimit),
			strconv.FormatFloat(r.ReviewFixed, 'f', 1, 64),
			strconv.FormatFloat(r.SecFixed, 'f', 1, 64),
			strconv.Itoa(r.Failed), wait, median, perBead)
		if o.byModel {
			cached := "-"
			if c := r.CachedPerBead; c != nil && *c != nil {
				cached = lowerBound(shortTokens(**c), r.Partial, r.Uncounted, r.Pending)
			}
			row = append(row, cached)
		}
		row = append(row, lowerBound(shortTokens(r.Tokens), r.Partial, r.Uncounted, r.Pending),
			strconv.Itoa(r.Uncounted), strconv.Itoa(r.Pending))
		rows[i] = row
	}
	keys, cached := "GROUP\t", ""
	if o.byDepot {
		keys += "DEPOT\t"
	}
	if o.byModel {
		keys, cached = keys+"MODEL\t", "CACHED/BEAD\t"
	}
	table(w, keys+"ORIGINATOR\tLABEL\tBEADS\tSENT BACK\tAT LIMIT\tREVIEW FIXED\tSEC FIXED\tFAILED\tWAIT\tMEDIAN BUILD\tTOKENS/BEAD\t"+cached+"TOKENS\tUNCOUNTED\tPENDING", rows)
	for _, b := range rep.best {
		if b.tooFew {
			fmt.Fprintf(w, "best %s: too few beads to compare\n", b.label)
			continue
		}
		fmt.Fprintf(w, "best %s: %s at %s sent back + repaired per bead (%d beads)\n",
			b.label, b.group, strconv.FormatFloat(b.perBead, 'f', 1, 64), b.beads)
	}
	for _, n := range rep.Now {
		if n.Route == nil {
			fmt.Fprintf(w, "now %s: no default route\n", n.Label)
			continue
		}
		fmt.Fprintf(w, "now %s: default %s -> %s", n.Label, n.Route.ID, n.Route.Groups)
		if len(n.SetAside) > 0 {
			fmt.Fprintf(w, " (own routes in %s)", strings.Join(n.SetAside, ", "))
		}
		fmt.Fprintln(w)
	}
	fmt.Fprintln(w, "BY HARNESS")
	kinds := make([][]string, len(rep.ByKind))
	for i, r := range rep.ByKind {
		hours, median := "-", "-"
		if r.Hours != nil {
			hours = *r.Hours
		}
		if r.Median != nil {
			median = *r.Median
		}
		stages := strings.Join(r.Stages, ", ")
		if stages == "" {
			stages = "-"
		}
		kinds[i] = []string{r.Kind, strconv.Itoa(r.Sessions), hours, median,
			lowerBound(shortTokens(r.Tokens), r.Partial, r.Uncounted, r.Pending),
			strconv.Itoa(r.Uncounted), strconv.Itoa(r.Pending), stages}
	}
	table(w, "KIND\tSESSIONS\tHOURS\tMEDIAN\tTOKENS\tUNCOUNTED\tPENDING\tSTAGES", kinds)
	fmt.Fprintln(w, "CREW")
	members := make([][]string, len(rep.Crew))
	for i, r := range rep.Crew {
		members[i] = []string{r.Member, strconv.Itoa(r.Sessions),
			lowerBound(shortTokens(r.Tokens), r.Partial, r.Uncounted, 0),
			strconv.Itoa(r.Uncounted)}
	}
	table(w, "MEMBER\tSESSIONS\tTOKENS\tUNCOUNTED", members)
}
