// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package metrics

import (
	"bufio"
	"io"
	"slices"
	"strconv"
	"strings"
)

// ContentType is the Prometheus text exposition format.
const ContentType = "text/plain; version=0.0.4; charset=utf-8"

// write renders every family; the caller holds r.mu. Series are sorted
// so consecutive scrapes diff cleanly.
func (r *registry) write(w io.Writer) error {
	b := bufio.NewWriter(w)
	for _, f := range r.families {
		if len(f.series) == 0 {
			continue
		}
		b.WriteString("# HELP " + f.name + " " + escapeHelp(f.help) + "\n")
		b.WriteString("# TYPE " + f.name + " " + f.kind.String() + "\n")
		keys := make([]string, 0, len(f.series))
		for k := range f.series {
			keys = append(keys, k)
		}
		slices.Sort(keys)
		for _, k := range keys {
			s := f.series[k]
			if f.kind == kindHistogram {
				writeHistogram(b, f, s)
				continue
			}
			sample(b, f.name, f.labels, s.labels, "", "", s.value)
		}
	}
	return b.Flush()
}

func writeHistogram(b *bufio.Writer, f *family, s *series) {
	var cum uint64
	for i, n := range s.counts {
		cum += n
		le := "+Inf"
		if i < len(f.buckets) {
			le = formatFloat(f.buckets[i])
		}
		sample(b, f.name+"_bucket", f.labels, s.labels, "le", le, float64(cum))
	}
	sample(b, f.name+"_sum", f.labels, s.labels, "", "", s.sum)
	sample(b, f.name+"_count", f.labels, s.labels, "", "", float64(s.count))
}

// sample writes one line; extra is an additional label such as le.
func sample(b *bufio.Writer, name string, labels, values []string, extra, extraValue string, v float64) {
	b.WriteString(name)
	if len(labels) > 0 || extra != "" {
		b.WriteByte('{')
		for i, l := range labels {
			if i > 0 {
				b.WriteByte(',')
			}
			b.WriteString(l + `="` + escapeLabel(values[i]) + `"`)
		}
		if extra != "" {
			if len(labels) > 0 {
				b.WriteByte(',')
			}
			b.WriteString(extra + `="` + extraValue + `"`)
		}
		b.WriteByte('}')
	}
	b.WriteByte(' ')
	b.WriteString(formatFloat(v))
	b.WriteByte('\n')
}

// formatFloat renders v as Prometheus expects; ±Inf come out as +Inf/-Inf.
func formatFloat(v float64) string { return strconv.FormatFloat(v, 'g', -1, 64) }

var (
	labelEscaper = strings.NewReplacer(`\`, `\\`, `"`, `\"`, "\n", `\n`)
	helpEscaper  = strings.NewReplacer(`\`, `\\`, "\n", `\n`)
)

func escapeLabel(s string) string { return labelEscaper.Replace(s) }
func escapeHelp(s string) string  { return helpEscaper.Replace(s) }
