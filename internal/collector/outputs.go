package collector

import (
	"context"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"github.com/kentrow/tapyr/internal/auth"
	"github.com/kentrow/tapyr/internal/buildinfo"
	"github.com/kentrow/tapyr/internal/config"
	"github.com/kentrow/tapyr/internal/output"
	"github.com/kentrow/tapyr/internal/output/buffer"
	"github.com/kentrow/tapyr/internal/output/otlp"
	"github.com/kentrow/tapyr/internal/output/prometheus"
	"github.com/kentrow/tapyr/internal/output/push"
	"github.com/kentrow/tapyr/internal/output/remotewrite"
	"github.com/kentrow/tapyr/internal/processing"
	"github.com/kentrow/tapyr/internal/runtime"
	"github.com/kentrow/tapyr/internal/series"
)

// runningOutput is an output and its sender loop.
type runningOutput struct {
	out   output.Output
	spec  config.OutputSpec
	creds *runtime.OutputCredentials
	// bufferDir is the directory of its disk buffer, empty without one.
	bufferDir string
	// dedup tells whether the output deduplicates samples by source
	// timestamp (push outputs).
	dedup bool
	// proc applies the processing rules of the output (nil without).
	proc *processing.Processor
	// maxSeries is the series limit of the output, 0 without (ADR 0014).
	maxSeries int
	// refusedSamples counts the samples dropped by the limit since start,
	// and refusing tells whether the output holds series back (for the
	// log of the transitions).
	refusedSamples atomic.Int64
	refusing       atomic.Bool
	cancel         context.CancelFunc
	done           chan struct{}
}

// target is the output as the series registry sees it.
func (ro *runningOutput) target(name string) series.Output {
	return series.Output{Name: name, Dedup: ro.dedup, Processor: ro.proc, MaxSeries: ro.maxSeries}
}

// RoutedTo returns whether a job instance of the graph sends to an output:
// a collected job producing metrics, sent to every output or to this one.
func RoutedTo(graph *runtime.Graph, output string) func(instance string) bool {
	outputs := map[string][]string{}
	for _, j := range graph.Jobs {
		if j.Role != config.RoleInventory {
			outputs[j.Name] = j.Outputs
		}
	}
	return func(instance string) bool {
		name, _, _ := strings.Cut(instance, "[")
		list, ok := outputs[name]
		return ok && (len(list) == 0 || slices.Contains(list, output))
	}
}

// reconcileLimits prepares the series registry for the outputs with a
// series limit, after a load: see series.Registry.Reconcile.
func (c *Collector) reconcileLimits(graph *runtime.Graph) {
	c.omu.RLock()
	defer c.omu.RUnlock()
	for name, ro := range c.outputs {
		if ro.maxSeries > 0 {
			c.series.Reconcile(ro.target(name), RoutedTo(graph, name))
		}
	}
}

// applyOutputs starts the outputs of a graph: an output whose spec did not
// change keeps running (the pull exposition keeps serving), others start
// afresh. Outputs absent from the graph are stopped.
func (c *Collector) applyOutputs(ctx context.Context, graph *runtime.Graph) {
	var stale []string
	next := map[string]*runningOutput{}
	c.omu.RLock()
	for _, o := range graph.Outputs {
		name := string(o.Metadata.Name)
		if prev, ok := c.outputs[name]; ok && reflect.DeepEqual(prev.spec, o.Spec) &&
			sameCredentials(prev.creds, graph.OutputCredentials[name]) {
			next[name] = prev
		}
	}
	var staleBuffers []string
	for name, ro := range c.outputs {
		if _, kept := next[name]; !kept {
			stale = append(stale, name)
			if ro.bufferDir != "" {
				staleBuffers = append(staleBuffers, ro.bufferDir)
			}
		}
	}
	c.omu.RUnlock()
	// A backend that does not answer must not hold the reload: the flush
	// is bounded as at shutdown; what it could not send stays in the disk
	// buffer, or is lost with a memory queue.
	flushCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), outputFlushTimeout)
	c.stopOutputs(flushCtx, stale)
	cancel()
	// The buffers that no output of the graph uses any more (an output
	// removed, its disk block removed, its path changed) are deleted once
	// the outputs started: a restarted output reopens its own.
	defer func() { c.removeBuffers(staleBuffers) }()

	c.omu.Lock()
	defer c.omu.Unlock()
	c.prom = nil
	for _, o := range graph.Outputs {
		name := string(o.Metadata.Name)
		ro, ok := next[name]
		if !ok {
			out, err := c.newOutput(o, graph.Settings.State.Path, graph.OutputCredentials[name])
			var proc *processing.Processor
			if err == nil {
				proc, err = processing.Compile(o.Spec.Processing)
			}
			if err != nil {
				// The compiler validated the output: this is not expected.
				c.logger.Error("output not started", "component", "output", "output", name, "error", err)
				continue
			}
			octx, cancel := context.WithCancel(context.WithoutCancel(ctx))
			ro = &runningOutput{
				out: out, spec: o.Spec, creds: graph.OutputCredentials[name], dedup: o.Spec.Type != config.OutputPrometheus,
				proc: proc, cancel: cancel, done: make(chan struct{}),
			}
			if q := o.Spec.Queue; q != nil && q.Disk != nil && o.Spec.Type != config.OutputPrometheus {
				ro.bufferDir = o.BufferDir(graph.Settings.State.Path)
			}
			if o.Spec.Limits != nil {
				ro.maxSeries = o.Spec.Limits.MaxSeries
			}
			go func() {
				defer close(ro.done)
				if err := out.Run(octx); err != nil {
					c.logger.Error("output stopped", "component", "output", "output", name, "error", err)
				}
			}()
			next[name] = ro
		}
		if prom, isProm := ro.out.(*prometheus.Output); isProm {
			c.prom = prom
		}
	}
	c.outputs = next
}

// newOutput builds an output of the configuration, with its disk buffer
// when it has one (ADR 0015); stateFile locates the default directory of
// the buffer.
func (c *Collector) newOutput(o *config.Output, stateFile string, creds *runtime.OutputCredentials) (output.Output, error) {
	name, spec := string(o.Metadata.Name), o.Spec
	if spec.Type == config.OutputPrometheus {
		return prometheus.New(name, spec.Prometheus.ExposeTimestamps, c.logger), nil
	}
	if creds != nil && !creds.Username.IsZero() {
		c.opts.Redactor.Add(auth.BasicCredentials(creds.Username.Reveal(), creds.Password.Reveal()))
	}
	queue := c.openBuffer(o, stateFile)
	switch spec.Type {
	case config.OutputRemoteWrite:
		return remotewrite.New(remotewrite.Options{
			Name: name, Spec: spec, Credentials: creds, Client: c.client, Clock: c.clock, Logger: c.logger,
			Observer: c.metrics, UserAgent: userAgent(), Queue: queue, Redact: c.redact,
		}), nil
	default:
		out, err := otlp.New(otlp.Options{
			Name: name, Spec: spec, Credentials: creds, Client: c.client, Clock: c.clock, Logger: c.logger,
			Observer: c.metrics, Version: buildinfo.Get().Version, InstanceID: c.instance, Queue: queue, Redact: c.redact,
		})
		if err != nil && queue.Buffer != nil {
			_ = queue.Buffer.Close()
		}
		return out, err
	}
}

// openBuffer opens the disk buffer of a push output, when it has one. A
// buffer that cannot be opened (a directory not writable, locked by
// another process) leaves the queue in memory, with an error in the log:
// the collection goes on.
func (c *Collector) openBuffer(o *config.Output, stateFile string) push.Options {
	q := o.Spec.Queue
	if q == nil || q.Disk == nil {
		return push.Options{}
	}
	dir := o.BufferDir(stateFile)
	b, err := buffer.Open(buffer.Options{Dir: dir, MaxSize: q.Disk.MaxSize.Bytes(), MaxAge: q.Disk.MaxAge.Std()})
	if err != nil {
		c.logger.Error("output disk buffer not opened: the queue keeps the samples in memory only", "component", "output",
			"output", o.Metadata.Name, "dir", dir, "error", err)
		return push.Options{}
	}
	return push.Options{Buffer: b, MaxAge: q.Disk.MaxAge.Std()}
}

// removeBuffers deletes the disk buffers of dirs that no running output
// uses, saying in the log what was dropped with them. c.omu must not be
// held.
func (c *Collector) removeBuffers(dirs []string) {
	if len(dirs) == 0 {
		return
	}
	c.omu.RLock()
	inUse := map[string]bool{}
	for _, ro := range c.outputs {
		if ro.bufferDir != "" {
			inUse[filepath.Clean(ro.bufferDir)] = true
		}
	}
	c.omu.RUnlock()
	for _, dir := range dirs {
		if inUse[filepath.Clean(dir)] {
			continue
		}
		points, err := buffer.Remove(dir)
		switch {
		case err != nil:
			c.logger.Warn("disk buffer of a removed output not deleted", "component", "output", "dir", dir, "error", err)
		case points > 0:
			c.logger.Warn("disk buffer of a removed output deleted with samples never delivered", "component", "output",
				"dir", dir, "dropped", points)
		default:
			c.logger.Info("disk buffer of a removed output deleted", "component", "output", "dir", dir)
		}
	}
}

// userAgent is the User-Agent of the requests of the push outputs.
func userAgent() string { return "tapyr/" + buildinfo.Get().Version }

// sameCredentials reports whether two resolved credentials are equal, so
// that an output whose secrets changed starts afresh on reload.
func sameCredentials(a, b *runtime.OutputCredentials) bool {
	if a == nil || b == nil {
		return a == b
	}
	if a.Username.Reveal() != b.Username.Reveal() || a.Password.Reveal() != b.Password.Reveal() || len(a.Headers) != len(b.Headers) {
		return false
	}
	for k, v := range a.Headers {
		if w, ok := b.Headers[k]; !ok || w.Reveal() != v.Reveal() {
			return false
		}
	}
	return true
}

// outputFlushTimeout bounds the flush of the outputs a reload stops.
const outputFlushTimeout = 10 * time.Second

// stopOutputs flushes and stops outputs that are no longer in use.
func (c *Collector) stopOutputs(ctx context.Context, names []string) {
	c.omu.Lock()
	stopping := make([]*runningOutput, 0, len(names))
	for _, name := range names {
		if ro, ok := c.outputs[name]; ok {
			stopping = append(stopping, ro)
			delete(c.outputs, name)
		}
	}
	c.omu.Unlock()
	for _, ro := range stopping {
		if err := ro.out.Flush(ctx); err != nil {
			c.logger.Warn("flushing output", "component", "output", "output", ro.out.Name(), "error", err)
		}
		ro.cancel()
		<-ro.done
	}
}
