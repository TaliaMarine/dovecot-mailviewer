// Package eval measures whether search finds things (docs/spec/05 §8, the quality gate of P2).
//
// The person writes 30 to 50 real questions from their own archive. Each has the search they would type and the message
// or messages that should come back, named by stable key. Every question is run through the same search the app uses,
// and the report says where the wanted message ranked and how long the answer took. The questions are private: the file
// is read from disk and nothing here sends it anywhere.
package eval

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"gopkg.in/yaml.v3"

	"github.com/TaliaMarine/dovecot-mailviewer/internal/search"
	"github.com/TaliaMarine/dovecot-mailviewer/internal/search/query"
)

// The pass bar of 05 §8 (P-2a): the wanted message is in the top 10, within 3 seconds, for at least 90% of the questions.
const (
	TopN         = 10
	PassShare    = 0.90
	TimeBar      = 3 * time.Second
	searchLimit  = 50 // how far down the ranking a miss is looked for, so that the report can say where it was
	MinQuestions = 30
)

// Question is one real question and what should answer it.
type Question struct {
	ID       string   `yaml:"id"`
	Question string   `yaml:"question"` // in the person's words, for them: the search does not read it
	Query    string   `yaml:"query"`    // what they would type in the box
	Filters  bool     `yaml:"filters"`  // true when they had to add operators (from:, after:, in:) beyond plain words
	Expect   []string `yaml:"expect"`   // stable keys of the messages that answer it: any one of them in the top 10 passes
	Note     string   `yaml:"note"`
}

// File is a question set.
type File struct {
	Questions []Question `yaml:"questions"`
}

// Load reads and checks a question file. It reports every problem at once, with the question it belongs to.
func Load(path string) (File, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return File{}, err
	}
	var f File
	dec := yaml.NewDecoder(strings.NewReader(string(b)))
	dec.KnownFields(true)
	if err := dec.Decode(&f); err != nil {
		return File{}, fmt.Errorf("%s: %w", path, err)
	}
	return f, f.Check()
}

// Check reports what is wrong with the set: a missing id, query or expected message, a query that does not parse, a
// repeated id.
func (f File) Check() error {
	var problems []string
	seen := map[string]bool{}
	for i, q := range f.Questions {
		name := q.ID
		if name == "" {
			name = fmt.Sprintf("#%d", i+1)
			problems = append(problems, name+": has no id")
		} else if seen[q.ID] {
			problems = append(problems, name+": the id is used twice")
		}
		seen[q.ID] = true
		if strings.TrimSpace(q.Query) == "" {
			problems = append(problems, name+": has no query")
		} else if _, err := query.Parse(q.Query); err != nil {
			problems = append(problems, fmt.Sprintf("%s: the query %q does not parse: %v", name, q.Query, err))
		}
		if len(q.Expect) == 0 {
			problems = append(problems, name+": names no expected message")
		}
		for _, k := range q.Expect {
			if !strings.Contains(k, ":") {
				problems = append(problems, fmt.Sprintf("%s: %q is not a stable key (they look like mid:abc@example.test)", name, k))
			}
		}
	}
	if len(problems) == 0 {
		return nil
	}
	return errors.New(strings.Join(problems, "\n"))
}

// Searcher is the search the app uses.
type Searcher interface {
	Search(ctx context.Context, userID int64, text string, limit int) ([]search.Hit, error)
}

// KeyLookup gives the stable key of each message, by its id in the index.
type KeyLookup func(ctx context.Context, ids []int64) (map[int64]string, error)

// PoolKeys looks stable keys up in a user's database.
func PoolKeys(pool *pgxpool.Pool) KeyLookup {
	return func(ctx context.Context, ids []int64) (map[int64]string, error) {
		rows, err := pool.Query(ctx, "select id, stable_key from contents where id = any($1::bigint[])", ids)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		out := make(map[int64]string, len(ids))
		for rows.Next() {
			var id int64
			var k string
			if err := rows.Scan(&id, &k); err != nil {
				return nil, err
			}
			out[id] = k
		}
		return out, rows.Err()
	}
}

// Result is what one question did.
type Result struct {
	ID       string
	Question string
	Query    string
	Filters  bool
	// Rank is where the best-placed expected message was, counting from 1; 0 when it was not in the first 50.
	Rank int
	// Found is how many of the expected messages were in the first 50.
	Found, Expected int
	Took            time.Duration
	// Pass is true when an expected message was in the top 10 and the answer came within 3 seconds.
	Pass bool
	// Err is why the search failed, when it did.
	Err string
}

// Report is the outcome of a set.
type Report struct {
	Results []Result
	// Passed is how many questions passed.
	Passed int
	// Recall is Passed over all the questions, the figure the bar is set on.
	Recall float64
	// Median, P95 and Max are the times of the answers.
	Median, P95, Max time.Duration
	// FiltersShare is the share of questions that needed an operator the person had to know to write.
	FiltersShare float64
	// Enough is false when the set has fewer than 30 questions: the bar is meant for 30 to 50.
	Enough bool
	// Pass is true when the recall reaches the bar and the set is big enough.
	Pass bool
}

// Run runs every question for one user.
func Run(ctx context.Context, s Searcher, keys KeyLookup, userID int64, f File) (Report, error) {
	var r Report
	var times []time.Duration
	filters := 0
	for _, q := range f.Questions {
		res := Result{ID: q.ID, Question: q.Question, Query: q.Query, Filters: q.Filters, Expected: len(q.Expect)}
		start := time.Now()
		hits, err := s.Search(ctx, userID, q.Query, searchLimit)
		res.Took = time.Since(start)
		if err != nil {
			if ctx.Err() != nil {
				return r, ctx.Err()
			}
			res.Err = err.Error()
		} else if len(hits) > 0 {
			ids := make([]int64, len(hits))
			for i, h := range hits {
				ids[i] = h.ID
			}
			ks, err := keys(ctx, ids)
			if err != nil {
				return r, err
			}
			want := make([]string, len(q.Expect))
			for i, k := range q.Expect {
				want[i] = strings.ToLower(strings.TrimSpace(k)) // stable keys are made lower case: a pasted Message-ID may not be
			}
			for i, h := range hits {
				if slices.Contains(want, strings.ToLower(ks[h.ID])) {
					res.Found++
					if res.Rank == 0 {
						res.Rank = i + 1
					}
				}
			}
		}
		res.Pass = res.Err == "" && res.Rank >= 1 && res.Rank <= TopN && res.Took <= TimeBar
		if res.Pass {
			r.Passed++
		}
		if q.Filters {
			filters++
		}
		times = append(times, res.Took)
		r.Results = append(r.Results, res)
	}
	if n := len(f.Questions); n > 0 {
		r.Recall = float64(r.Passed) / float64(n)
		r.FiltersShare = float64(filters) / float64(n)
		sort.Slice(times, func(i, j int) bool { return times[i] < times[j] })
		r.Median = times[n/2]
		r.P95 = times[min(n-1, n*95/100)]
		r.Max = times[n-1]
	}
	r.Enough = len(f.Questions) >= MinQuestions
	r.Pass = r.Enough && r.Recall >= PassShare
	return r, nil
}

// String is the report as the person reads it: the misses first, then the figures.
func (r Report) String() string {
	var b strings.Builder
	fmt.Fprintf(&b, "Search quality, %d questions\n\n", len(r.Results))
	for _, x := range r.Results {
		if x.Pass {
			continue
		}
		fmt.Fprintf(&b, "MISS  %-24s %q\n", x.ID, x.Query)
		switch {
		case x.Err != "":
			fmt.Fprintf(&b, "      the search failed: %s\n", x.Err)
		case x.Rank == 0:
			fmt.Fprintf(&b, "      the wanted message is not in the first %d results (%d of %d found)\n", searchLimit, x.Found, x.Expected)
		case x.Rank > TopN:
			fmt.Fprintf(&b, "      the wanted message is result %d, not in the top %d\n", x.Rank, TopN)
		default:
			fmt.Fprintf(&b, "      it was found at %d but took %s (the bar is %s)\n", x.Rank, x.Took.Round(time.Millisecond), TimeBar)
		}
	}
	fmt.Fprintf(&b, "\nrecall@%d      %d of %d = %.0f%%  (the bar is %.0f%%)\n", TopN, r.Passed, len(r.Results), r.Recall*100, PassShare*100)
	fmt.Fprintf(&b, "time           median %s, p95 %s, slowest %s  (the bar is %s each)\n",
		r.Median.Round(time.Millisecond), r.P95.Round(time.Millisecond), r.Max.Round(time.Millisecond), TimeBar)
	fmt.Fprintf(&b, "needed filters %.0f%% of the questions had to use an operator\n", r.FiltersShare*100)
	if !r.Enough {
		fmt.Fprintf(&b, "\nThe bar is set on %d to 50 questions; there are %d, so this run cannot pass the gate.\n", MinQuestions, len(r.Results))
	}
	if r.Pass {
		b.WriteString("\nPASS\n")
	} else {
		b.WriteString("\nFAIL\n")
	}
	return b.String()
}
