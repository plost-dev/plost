package plost

import (
	"context"
	"encoding/binary"
	"errors"
	"net/url"
	"slices"
)

// Sort each visitor only once for the low-cardinality dimensions. A label
// belongs to a single dimension. After sorting we need just its last visitor
// ordinal, even if that visitor has many different combinations of labels.
type historyLabel struct {
	name        string
	last, count int64
}

func (a *App) historyDimensions(ctx context.Context, site int64, r Range, q url.Values, budget int64) (map[string][]Row, error) {
	release, err := nativeMergeSlot(ctx)
	if err != nil {
		return nil, err
	}
	defer release()
	runs := a.newNativeRuns(ctx)
	defer runs.close()
	w, args := where(site, r, q)
	rows, err := a.rdb.QueryContext(ctx, "SELECT session_visitor_id,user_id,referrer_source,country_code,browser,os,device,language,screen,hostname,utm_medium,utm_source,utm_campaign FROM events_v2 WHERE "+w+" AND name='pageview'", args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	names := [...]string{"referrer_source", "country_code", "browser", "os", "device", "language", "screen", "hostnames", "utmMediums", "utm", "campaigns", "channels", "aiSources"}
	const (
		sourceIndex  = 0
		mediumIndex  = 8
		channelIndex = 11
		aiIndex      = 12
	)
	var labels [len(names)]string
	var indexes [len(names)]map[string]uint32
	for i := range indexes {
		indexes[i] = make(map[string]uint32)
	}
	// Zero means this dimension excludes the empty label. Include empty
	// values for the seven top-level visitor rankings as before.
	table := []historyLabel{{}}
	var visitor, user, lastSource, lastMedium, channel string
	dest := []any{&visitor, &user}
	for i := range labels[:channelIndex] {
		dest = append(dest, &labels[i])
	}
	budget /= 2
	var buf [len(names) * 5]byte
	for rows.Next() {
		if err = rows.Scan(dest...); err != nil {
			return nil, err
		}
		if visitor == "" {
			visitor = user
		}
		if channel == "" || lastSource != labels[sourceIndex] || lastMedium != labels[mediumIndex] {
			lastSource, lastMedium = labels[sourceIndex], labels[mediumIndex]
			channel = nativeChannel(lastSource, lastMedium)
		}
		labels[channelIndex], labels[aiIndex] = channel, ""
		if channel == "ai" {
			labels[aiIndex] = labels[sourceIndex]
		}
		vector := buf[:0]
		for i, name := range labels {
			if i == aiIndex && channel != "ai" || i >= len(nativeVisitorDimensions) && i < channelIndex && name == "" {
				continue
			}
			id := indexes[i][name]
			if id == 0 {
				budget -= 160 + int64(len(name))
				// Imported high-cardinality labels still use independent rankings.
				if budget < 0 {
					return nil, nil
				}
				id = uint32(len(table))
				indexes[i][name] = id
				table = append(table, historyLabel{name: name})
			}
			vector = binary.AppendUvarint(vector, uint64(id))
		}
		if err = runs.add(nativeKey(visitor), string(vector)); err != nil {
			return nil, err
		}
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	if err = rows.Close(); err != nil {
		return nil, err
	}
	var prev string
	var ordinal int64
	err = runs.each(func(item runItem) error {
		if ordinal == 0 || prev != item.key {
			ordinal++
			prev = item.key
		}
		codes := []byte(item.value)
		for len(codes) > 0 {
			id, n := binary.Uvarint(codes)
			if n <= 0 || id == 0 || id >= uint64(len(table)) {
				return errors.New("invalid OpenDB report dimension")
			}
			label := &table[id]
			if label.last != ordinal {
				label.count++
				label.last = ordinal
			}
			codes = codes[n:]
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	result := map[string][]Row{"__overviewVisitors": {{Value: ordinal}}}
	for i, col := range names {
		limit := 50
		if col == "country_code" {
			limit = 300
		} else if i >= len(nativeVisitorDimensions) {
			limit = 200
		}
		counts := make(map[string]int64, len(indexes[i]))
		for _, id := range indexes[i] {
			label := table[id]
			counts[label.name] = label.count
		}
		result[col] = slices.Clone(nativeRankedRows(counts, limit))
	}
	return result, ctx.Err()
}
