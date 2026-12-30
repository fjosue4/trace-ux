package store

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"log"
	"time"
)

// A single worker owns all DOM reconstruction. Never decompress replay blobs
// on an MCP request goroutine or while holding the sole SQLite writer.
type aiReplayWorker struct {
	origin   string
	capacity func() bool
	cancel   context.CancelFunc
	done     chan struct{}
	requests chan aiReplayRequest
}

type aiReplayRequest struct {
	site     int64
	session  string
	from, to int64
	before   int64
	beforeID string
}

func (s *Store) ConfigureAIReplay(origin string, capacity func() bool) {
	s.replayMu.Lock()
	defer s.replayMu.Unlock()
	if w := s.replayWorker; w != nil {
		if w.origin == origin {
			return
		}
		w.cancel()
		<-w.done
		s.replayWorker = nil
	}
	if origin != "" {
		ctx, cancel := context.WithCancel(context.Background())
		w := &aiReplayWorker{origin: origin, capacity: capacity, cancel: cancel, done: make(chan struct{}), requests: make(chan aiReplayRequest, 16)}
		s.replayWorker = w
		go s.runAIReplay(ctx, w)
	}
}

// QueueAIReplay prioritizes a direct lookup or a recent search window. A
// full queue never stalls the MCP reader. The periodic pass also covers
// older recordings, newly granted sites and recordings that finished later.
func (s *Store) QueueAIReplay(site int64, session string, from, to int64) {
	s.replayMu.Lock()
	defer s.replayMu.Unlock()
	if s.replayWorker == nil || site <= 0 {
		return
	}
	select {
	case s.replayWorker.requests <- aiReplayRequest{site: site, session: session, from: from, to: to}:
	default:
	}
}

const aiReplaySites = `SELECT DISTINCT a.site_id FROM ai_sites a JOIN ai_grants g ON g.id=a.grant_id
 WHERE g.expires>unixepoch() AND g.code_hash IS NULL AND g.access_hash IS NOT NULL AND (g.access_until>unixepoch() OR g.refresh_hash IS NOT NULL)
 AND instr(' '||g.scopes||' ',' sessions ')>0
 AND g.issuer=?`

func (s *Store) runAIReplay(ctx context.Context, w *aiReplayWorker) {
	defer close(w.done)
	tick := time.NewTicker(2 * time.Minute)
	defer tick.Stop()
	// Recheck eligibility even on a long backfill. Keyset pagination avoids
	// rescanning every already-built session on each step through a site.
	var windows []aiReplayRequest
	var batch []aiReplayRequest
	var checkAt time.Time
	refresh := true
	for ctx.Err() == nil {
		if refresh && len(windows) == 0 && len(batch) == 0 {
			refresh = false
			rows, err := s.readDB.QueryContext(ctx, aiReplaySites, w.origin)
			if err == nil {
				for rows.Next() {
					var site int64
					if err = rows.Scan(&site); err != nil {
						break
					}
					windows = append(windows, aiReplayRequest{site: site, to: time.Now().Unix() + 1})
				}
				rows.Close()
			}
		}
		var job aiReplayRequest
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			refresh = true
			continue
		case job = <-w.requests:
		default:
			if len(batch) > 0 {
				job, batch = batch[0], batch[1:]
			} else if len(windows) > 0 {
				job, windows = windows[0], windows[1:]
			} else {
				select {
				case <-ctx.Done():
					return
				case <-tick.C:
					refresh = true
					continue
				case job = <-w.requests:
				}
			}
		}
		var err error
		if job.session == "" {
			// Sample a bounded batch; leave direct requests priority over
			// background work. Never accumulate unbounded window requests.
			if len(batch) < 64 {
				var next []aiReplayRequest
				next, err = s.aiReplayCandidates(ctx, job)
				batch = append(next, batch...)
				if len(next) == 32 && len(windows) < 128 {
					last := next[len(next)-1]
					job.before, job.beforeID = last.before, last.session
					windows = append(windows, job)
				}
			}
		} else {
			if w.capacity != nil && time.Now().After(checkAt) {
				for !w.capacity() {
					select {
					case <-ctx.Done():
						return
					case <-time.After(time.Minute):
					}
				}
				checkAt = time.Now().Add(time.Second)
			}
			err = s.indexAIReplay(ctx, job.site, job.session, w.origin)
		}
		delay := 25 * time.Millisecond
		if err != nil && ctx.Err() == nil {
			log.Printf("AI replay indexing paused after database error: %v", err)
			delay = 3 * time.Second
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(delay):
		}
	}
}

func (s *Store) aiReplayCandidates(ctx context.Context, job aiReplayRequest) ([]aiReplayRequest, error) {
	q := `SELECT s.id,s.started_at FROM sessions s WHERE s.site_id=? AND s.started_at>=? AND s.started_at<?
 AND EXISTS(SELECT 1 FROM chunks c WHERE c.session_id=s.id)
 AND NOT EXISTS(SELECT 1 FROM ai_replay_state r WHERE r.session_id=s.id AND r.status<>'pending')`
	if job.from == 0 {
		q += " AND s.last_seen < unixepoch()-60"
	}
	args := []any{job.site, job.from, job.to}
	if job.beforeID != "" {
		q += " AND (s.started_at,s.id)<(?,?)"
		args = append(args, job.before, job.beforeID)
	}
	rows, err := s.readDB.QueryContext(ctx, q+" ORDER BY s.started_at DESC,s.id DESC LIMIT 32", args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var batch []aiReplayRequest
	for rows.Next() {
		var id string
		var started int64
		if err := rows.Scan(&id, &started); err != nil {
			return nil, err
		}
		batch = append(batch, aiReplayRequest{site: job.site, session: id, before: started})
	}
	return batch, rows.Err()
}

const maxAIReplayEvents = 4096

func (s *Store) indexAIReplay(ctx context.Context, site int64, id, origin string) error {
	// Capture a unique generation. Chunk changes, session deletion or ID
	// reuse invalidate this exact generation even during reconstruction.
	generation := rand.Text()
	res, err := s.DB.ExecContext(ctx, `INSERT INTO ai_replay_state(session_id,status,generation)
 SELECT id,'pending',? FROM sessions WHERE id=? AND site_id=? AND site_id IN (`+aiReplaySites+`)
 AND EXISTS(SELECT 1 FROM chunks WHERE session_id=sessions.id)
 ON CONFLICT(session_id) DO UPDATE SET generation=excluded.generation WHERE status='pending'`, generation, id, site, origin)
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err != nil || n == 0 {
		return err
	}
	events, status, err := s.scanAIReplay(ctx, id, generation)
	if err != nil {
		return err
	}
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	res, err = tx.ExecContext(ctx, `UPDATE ai_replay_state SET status=? WHERE session_id=? AND generation=?
 AND ? IN (`+aiReplaySites+`)`, status, id, generation, site, origin)
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err != nil || n == 0 {
		return err
	}
	insert, err := tx.PrepareContext(ctx, `INSERT INTO ai_replay_events(session_id,ordinal,timestamp_ms,kind,url,element,label,x,y,node_id) VALUES (?,?,?,?,?,?,?,?,?,?)`)
	if err != nil {
		return err
	}
	defer insert.Close()
	for i, e := range events {
		if _, err := insert.ExecContext(ctx, id, i, e.Time, e.Kind, e.URL, e.Element, e.Label, e.X, e.Y, e.NodeID); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (s *Store) scanAIReplay(ctx context.Context, id, generation string) ([]aiReplayEvent, string, error) {
	var parser aiReplayParser
	var events []aiReplayEvent
	var seq int64 = -1
	var consumed int64
	status := "ready"
	for chunks := 1; ; chunks++ {
		var data []byte
		old := seq
		err := s.readDB.QueryRowContext(ctx, `SELECT seq,data FROM chunks WHERE session_id=? AND seq>?
 AND EXISTS(SELECT 1 FROM ai_replay_state WHERE session_id=? AND generation=?) ORDER BY seq LIMIT 1`, id, seq, id, generation).Scan(&seq, &data)
		if errors.Is(err, sql.ErrNoRows) {
			break
		}
		if err != nil {
			return nil, "", err
		}
		if seq != old+1 {
			status = "partial"
			parser = aiReplayParser{}
		}
		n, err := feedAIReplayChunk(ctx, &parser, data, &events)
		consumed += n
		if err != nil {
			status = "partial"
			parser = aiReplayParser{}
		}
		if len(events) >= maxAIReplayEvents || consumed >= 256<<20 || chunks >= 4096 {
			status = "partial"
			break
		}
		// No sleeping with a database connection or snapshot held.
		select {
		case <-ctx.Done():
			return nil, "", ctx.Err()
		case <-time.After(5 * time.Millisecond):
		}
	}
	events = append(events, parser.finish()...)
	if len(events) > maxAIReplayEvents {
		status = "partial"
		events = events[:maxAIReplayEvents]
	}
	if status == "partial" && len(events) == 0 {
		status = "failed"
	}
	return events, status, nil
}

func feedAIReplayChunk(ctx context.Context, p *aiReplayParser, data []byte, out *[]aiReplayEvent) (int64, error) {
	gz, err := gzip.NewReader(bytes.NewReader(data))
	if err != nil {
		return 0, err
	}
	defer gz.Close()
	budget := int64(IngestBodyLimit) + 1
	reader := &io.LimitedReader{R: gz, N: budget}
	dec := json.NewDecoder(reader)
	if t, err := dec.Token(); err != nil || t != json.Delim('[') {
		return budget - reader.N, errors.New("invalid replay chunk")
	}
	var raw json.RawMessage
	for dec.More() {
		if ctx.Err() != nil {
			return budget - reader.N, ctx.Err()
		}
		if err := dec.Decode(&raw); err != nil {
			return budget - reader.N, err
		}
		items, err := p.feed(raw)
		if err != nil {
			return budget - reader.N, err
		}
		*out = append(*out, items...)
		if len(*out) >= maxAIReplayEvents {
			return budget - reader.N, nil
		}
	}
	if t, err := dec.Token(); err != nil || t != json.Delim(']') || dec.Decode(&raw) != io.EOF || reader.N <= 0 {
		return budget - reader.N, errors.New("invalid replay chunk")
	}
	return budget - reader.N, nil
}
