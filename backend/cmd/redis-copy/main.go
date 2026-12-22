// Command redis-copy copies every key, with its remaining lifetime, from one
// Redis to another. It only reads the source. Without -apply it reports what
// it would copy, so an operator can see which key families share the source.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"os"
	"os/signal"
	"path"
	"sort"
	"strings"
	"syscall"
	"time"

	"github.com/redis/go-redis/v9"
)

const batchSize = 1000

type patterns []string

func (p *patterns) String() string { return strings.Join(*p, ",") }

func (p *patterns) Set(value string) error {
	if _, err := path.Match(value, ""); err != nil || value == "" {
		return fmt.Errorf("invalid key pattern %q", value)
	}
	*p = append(*p, value)
	return nil
}

func (p patterns) match(key string) bool {
	for _, pattern := range p {
		// Redis keys may contain "/", which path.Match treats as a separator.
		if ok, _ := path.Match(pattern, strings.ReplaceAll(key, "/", "_")); ok {
			return true
		}
	}
	return false
}

type options struct {
	exclude patterns
	apply   bool
}

type report struct {
	copied   map[string]int
	excluded map[string]int
	expired  int
}

func main() {
	if err := run(os.Stdout); err != nil {
		log.Print(err)
		os.Exit(1)
	}
}

func run(out io.Writer) error {
	var opts options
	from := flag.String("from-env", "REDIS_URL", "environment variable holding the source URL")
	to := flag.String("to-env", "TARGET_REDIS_URL", "environment variable holding the target URL")
	timeout := flag.Duration("timeout", 5*time.Minute, "overall time limit")
	flag.Var(&opts.exclude, "exclude", "key pattern to leave out, e.g. rq:* (repeatable)")
	flag.BoolVar(&opts.apply, "apply", false, "write the keys to the target")
	flag.Parse()

	source, err := connect(*from)
	if err != nil {
		return err
	}
	defer source.Close()
	target, err := connect(*to)
	if err != nil {
		return err
	}
	defer target.Close()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	ctx, cancel := context.WithTimeout(ctx, *timeout)
	defer cancel()

	result, err := copyKeys(ctx, source, target, opts)
	result.print(out, opts.apply)
	return err
}

// connect never includes the URL in an error: it carries the password.
func connect(env string) (*redis.Client, error) {
	opt, err := redis.ParseURL(os.Getenv(env))
	if err != nil {
		return nil, fmt.Errorf("%s does not hold a valid Redis URL", env)
	}
	opt.PoolSize = 2
	return redis.NewClient(opt), nil
}

func copyKeys(ctx context.Context, source, target *redis.Client, opts options) (report, error) {
	result := report{copied: map[string]int{}, excluded: map[string]int{}}
	if err := checkTarget(ctx, source, target, opts); err != nil {
		return result, err
	}
	seen := map[string]bool{} // SCAN may return a key more than once
	var cursor uint64
	for {
		keys, next, err := source.Scan(ctx, cursor, "*", batchSize).Result()
		if err != nil {
			return result, fmt.Errorf("scan source: %w", err)
		}
		var batch []string
		for _, key := range keys {
			if seen[key] {
				continue
			}
			seen[key] = true
			if opts.exclude.match(key) {
				result.excluded[family(key)]++
				continue
			}
			batch = append(batch, key)
		}
		if err := copyBatch(ctx, source, target, batch, opts, &result); err != nil {
			return result, err
		}
		if cursor = next; cursor == 0 {
			return result, nil
		}
	}
}

func checkTarget(ctx context.Context, source, target *redis.Client, opts options) error {
	sourceID, err := serverID(ctx, source)
	if err != nil {
		return fmt.Errorf("read source: %w", err)
	}
	targetID, err := serverID(ctx, target)
	if err != nil {
		return fmt.Errorf("read target: %w", err)
	}
	if sourceID == targetID {
		return errors.New("source and target are the same Redis database")
	}
	size, err := target.DBSize(ctx).Result()
	if err != nil {
		return fmt.Errorf("read target: %w", err)
	}
	// Merging would revive queue entries that the source has since finished.
	if size > 0 && opts.apply {
		return fmt.Errorf("target already has %d keys; it must be empty", size)
	}
	return nil
}

func serverID(ctx context.Context, client *redis.Client) (string, error) {
	info, err := client.Info(ctx, "server").Result()
	if err != nil {
		return "", err
	}
	for _, line := range strings.Split(info, "\n") {
		if id, ok := strings.CutPrefix(strings.TrimSpace(line), "run_id:"); ok && id != "" {
			return fmt.Sprintf("%s/%d", id, client.Options().DB), nil
		}
	}
	return fmt.Sprintf("%s/%d", client.Options().Addr, client.Options().DB), nil
}

func copyBatch(ctx context.Context, source, target *redis.Client, keys []string, opts options, result *report) error {
	if len(keys) == 0 {
		return nil
	}
	dumps := make([]*redis.StringCmd, len(keys))
	ttls := make([]*redis.DurationCmd, len(keys))
	read := source.Pipeline()
	for i, key := range keys {
		// TTL first: a key that expires in between has no dump and is skipped,
		// so it can never be restored without its lifetime.
		ttls[i], dumps[i] = read.PTTL(ctx, key), read.Dump(ctx, key)
	}
	if _, err := read.Exec(ctx); err != nil && !errors.Is(err, redis.Nil) {
		return fmt.Errorf("read source keys: %w", err)
	}
	write := target.Pipeline()
	for i, key := range keys {
		value, err := dumps[i].Result()
		ttl := ttls[i].Val() // -1: no expiry, -2: gone, 0: expires within 1ms
		if errors.Is(err, redis.Nil) || ttl == -2 || ttl == 0 {
			result.expired++
			continue
		}
		if err != nil {
			return fmt.Errorf("read a %s key: %w", family(key), err)
		}
		result.copied[family(key)]++
		if !opts.apply {
			continue
		}
		write.Restore(ctx, key, max(ttl, 0), value)
	}
	if write.Len() == 0 {
		return nil
	}
	if _, err := write.Exec(ctx); err != nil {
		return fmt.Errorf("write target keys: %w", err)
	}
	return nil
}

// family is the part of a key that is safe to print: the rest can hold chat,
// customer and message ids.
func family(key string) string {
	name, _, found := strings.Cut(key, ":")
	if !found {
		return "(no prefix)"
	}
	return name
}

func (r report) print(out io.Writer, applied bool) {
	verb := "would copy"
	if applied {
		verb = "copied"
	}
	printFamilies(out, verb, r.copied)
	printFamilies(out, "excluded", r.excluded)
	fmt.Fprintf(out, "expired while reading: %d\n", r.expired)
}

func printFamilies(out io.Writer, verb string, families map[string]int) {
	names, total := make([]string, 0, len(families)), 0
	for name, count := range families {
		names = append(names, name)
		total += count
	}
	sort.Strings(names)
	fmt.Fprintf(out, "%s: %d keys\n", verb, total)
	for _, name := range names {
		fmt.Fprintf(out, "  %-40s %d\n", name, families[name])
	}
}
