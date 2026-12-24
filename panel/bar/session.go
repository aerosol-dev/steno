package bar

import (
	"bytes"
	"context"
	"errors"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"steno"
	"steno/audio"
	"steno/live"
	"steno/llm"
	"steno/platform"
	"steno/vad"
)

// startSession runs one full dictation lifecycle on its own goroutine.
// Capture begins immediately; the UI is shown after capture is live.
func (c *Controller) startSession(device string) {
	t0 := time.Now()
	firstLive.Store(false)
	c.mu.Lock()
	if c.busy {
		c.mu.Unlock()
		return
	}
	c.busy = true
	select {
	case <-c.finishCh:
	default:
	}
	select {
	case <-c.cancelCh:
	default:
	}
	c.mu.Unlock()

	// Escape cancels an active dictation just like the bar X button. Bind it
	// only for the session so the destination app gets Escape at other times.
	if c.bindEscape != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 1500*time.Millisecond)
		binding, berr := c.bindEscape(ctx, escapeCancelCommand(), func() { c.Quit() })
		cancel()
		if berr != nil {
			Logf("escape cancel unavailable: %v", berr)
		} else if binding != nil {
			Logf("escape cancel bound")
			defer func() {
				if err := binding.Close(); err != nil {
					Logf("escape cancel unbind failed: %v", err)
				} else {
					Logf("escape cancel unbound")
				}
			}()
		}
	}

	c.mu.Lock()
	tx := c.tx
	c.mu.Unlock()
	if tx == nil {
		Logf("preloaded engine missing - loading inline")
		c.setPhase(phaseLoading)
		c.mu.Lock()
		eng := c.eng
		c.mu.Unlock()
		if eng == nil {
			built, berr := c.buildEngine()
			if berr != nil {
				c.fail("engine: " + berr.Error())
				return
			}
			eng = built
			c.mu.Lock()
			c.eng = eng
			c.mu.Unlock()
		}
		loaded, err := eng.Load(context.Background())
		if err != nil {
			c.fail("engine: " + err.Error())
			return
		}
		c.mu.Lock()
		c.tx = loaded
		c.mu.Unlock()
		tx = loaded
	}

	device2 := device
	if device2 == "" {
		device2 = c.opts.Device
	}
	stream, err := c.startStream(context.Background(), audio.Options{Device: device2})
	if err != nil {
		Logf("FAIL capture: %v", err)
		c.fail("capture: " + err.Error())
		return
	}

	// Prefer a native streaming model (Parakeet Unified English). Models
	// without streaming hooks keep the shared rolling live loop.
	var streamSess steno.StreamSession
	var liveSess *live.Session
	if stx, ok := tx.(steno.StreamingTranscriber); ok {
		if ss, serr := stx.NewStream(context.Background()); serr == nil {
			streamSess = ss
			Logf("live mode: streaming engine")
		} else {
			Logf("streaming unavailable (%v), using rolling preview", serr)
		}
	}
	if streamSess == nil {
		liveSess, err = live.Start(tx, 16000, live.Callbacks{
			FloorMult: vadSensitivity(),
			OnUpdate: func(snapshot string) {
				logLiveUpdate(t0, snapshot)
				c.emit("live", snapshot)
			},
		})
		if err != nil {
			_, _ = stream.Stop()
			c.fail("live: " + err.Error())
			return
		}
		Logf("live mode: rolling preview")
	}

	if c.ui != nil {
		active := c.logFocusedWindow("before show")
		showTarget := captureFocusTarget(active)
		c.ui.Show()
		c.logFocusedWindow("after show")
		if showTarget.Address != "" {
			go c.restoreStolenFocus(showTarget)
		}
	}
	Logf("capture started (+%v)", time.Since(t0).Round(time.Millisecond))

	var (
		streamCh      chan []byte
		streamFeedDn  chan struct{}
		streamFeedErr atomic.Bool
	)
	if streamSess != nil {
		streamCh = make(chan []byte, 64)
		streamFeedDn = make(chan struct{})
		go func() {
			defer close(streamFeedDn)
			lastCommitted, lastTentative := "", ""
			first := true
			for chunk := range streamCh {
				snap, ferr := streamSess.Feed(context.Background(), chunk)
				if ferr != nil {
					streamFeedErr.Store(true)
					Logf("stream feed failed: %v", ferr)
					continue
				}
				committed := strings.TrimSpace(snap.Committed)
				tentative := strings.TrimSpace(snap.Tentative)
				if !first && committed == lastCommitted && tentative == lastTentative {
					continue
				}
				first = false
				lastCommitted, lastTentative = committed, tentative
				display := committed
				if display != "" && tentative != "" {
					display += " " + tentative
				} else if display == "" {
					display = tentative
				}
				logLiveUpdate(t0, display)
				c.emit("live", map[string]string{"confirmed": committed, "partial": tentative})
			}
		}()
	}

	var (
		pcmMu  sync.Mutex
		allPCM []byte
	)
	fedBytes := new(atomic.Int64)
	feedDone := make(chan struct{})
	go func() {
		defer close(feedDone)
		chunk := make([]byte, 8192)
		var lastLevel time.Time
		for {
			n, err := stream.ReadChunk(chunk)
			if n > 0 {
				data := bytes.Clone(chunk[:n])
				pcmMu.Lock()
				allPCM = append(allPCM, data...)
				pcmMu.Unlock()
				if streamSess != nil {
					streamCh <- data
				} else {
					liveSess.Feed(data)
				}
				fedBytes.Add(int64(n))
				if now := time.Now(); now.Sub(lastLevel) >= 40*time.Millisecond {
					lastLevel = now
					c.emit("level", rmsLevel(chunk[:n]))
				}
			}
			if err != nil {
				return
			}
		}
	}()

	c.mu.Lock()
	c.sess = liveSess
	c.streamSess = streamSess
	c.stream = stream
	c.start = time.Now()
	startedAt := c.start
	c.mu.Unlock()
	c.setPhase(phaseRecording)
	Logf("live session ready (+%v)", time.Since(t0).Round(time.Millisecond))

	go func() {
		t := time.NewTicker(400 * time.Millisecond)
		defer t.Stop()
		for range t.C {
			c.mu.Lock()
			busy := c.busy && c.phase == phaseRecording
			st := c.start
			c.mu.Unlock()
			if !busy {
				return
			}
			c.emit("elapsed", int(time.Since(st).Seconds()))
		}
	}()

	var cancelled bool
	select {
	case <-c.finishCh:
	case <-c.cancelCh:
		cancelled = true
	}

	if cancelled {
		Logf("cancelled - discarding")
		_, _ = stream.Stop()
		<-feedDone
		if streamSess != nil {
			close(streamCh)
			<-streamFeedDn
			streamSess.Cancel()
			_ = streamSess.Close()
		}
		c.endSession()
		return
	}
	c.setPhase(phaseFinishing)
	duration := time.Since(startedAt)
	Logf("finish signal, recording lasted %v, %d bytes fed", duration.Round(time.Millisecond), fedBytes.Load())

	if _, err = stream.Stop(); err != nil {
		<-feedDone
		if streamSess != nil {
			close(streamCh)
			<-streamFeedDn
			streamSess.Cancel()
			_ = streamSess.Close()
		}
		c.fail("capture stop: " + err.Error())
		return
	}
	<-feedDone
	pcmMu.Lock()
	finalPCM := bytes.Clone(allPCM)
	pcmMu.Unlock()

	if os.Getenv("STENO_SAVE_AUDIO") != "" {
		saveDiagnosticAudio(finalPCM)
	}

	var text string
	if streamSess != nil {
		close(streamCh)
		<-streamFeedDn
		snap, ferr := streamSess.Finalize(context.Background())
		_ = streamSess.Close()
		if ferr != nil || streamFeedErr.Load() {
			if ferr != nil {
				Logf("stream finalize failed (%v), falling back to offline final", ferr)
			} else {
				Logf("stream feed error seen, falling back to offline final")
			}
			text = live.FinalText(context.Background(), tx, finalPCM, 16000, vadSensitivity())
			if text == "" {
				text = strings.TrimSpace(snap.Text)
			}
		} else if finalizeMode() == "batch" {
			// Full-context batch decode wins for the final text: streaming
			// chunks lose cross-chunk context. The streaming snapshot only
			// covers silence, where VAD finds nothing to decode.
			text = live.FinalText(context.Background(), tx, finalPCM, 16000, vadSensitivity())
			if text == "" {
				text = strings.TrimSpace(snap.Text)
				if text == "" {
					text = strings.TrimSpace(snap.Committed + " " + snap.Tentative)
				}
			}
			Logf("batch final: %d chars", len(text))
		} else {
			text = strings.TrimSpace(snap.Text)
			if text == "" {
				text = strings.TrimSpace(snap.Committed + " " + snap.Tentative)
			}
			if text == "" && vad.HasSpeechEnergy(finalPCM, 16000) {
				Logf("stream final empty with speech energy, falling back to offline final")
				text = live.FinalText(context.Background(), tx, finalPCM, 16000, vadSensitivity())
			}
			Logf("stream final: %d chars", len(text))
		}
	} else {
		text = liveSess.Stop()
	}
	c.finalText(text, startedAt, duration)
}

var firstLive atomic.Bool

// logLiveUpdate writes the first live update and per-update diagnostics.
func logLiveUpdate(t0 time.Time, snapshot string) {
	if firstLive.CompareAndSwap(false, true) {
		Logf("first live update at +%v: %q", time.Since(t0).Round(time.Millisecond), snapshot)
		return
	}
	if os.Getenv("STENO_TICK_LOG") != "0" {
		Logf("tick +%v: %q", time.Since(t0).Round(time.Millisecond), snapshot)
	}
}

// finalText delivers the transcript, shows done, hides the bar and returns
// to idle.
func (c *Controller) finalText(text string, startedAt time.Time, duration time.Duration) {
	if !c.finalizing.CompareAndSwap(false, true) {
		return
	}
	defer c.finalizing.Store(false)

	text = strings.TrimSpace(text)
	Logf("final transcript: %d chars: %q", len(text), text)
	if text == "" {
		if c.ui != nil {
			c.ui.NotifyError("nothing heard - recording discarded")
		}
		c.sleep(c.emptyHold)
		c.endSession()
		return
	}

	c.emit("live", text)
	rawText := text

	if cleanupEnabled() {
		c.setPhase(phaseCleaning)
		cleaned, err := c.cleanupTranscript(text)
		switch {
		case err == nil:
			if cleaned != "" {
				Logf("cleanup: %d -> %d chars: %q", len(text), len(cleaned), cleaned)
				text = cleaned
			}
		case errors.Is(err, errCleanupCancelled), errors.Is(err, context.Canceled):
			Logf("cleanup cancelled (raw text delivered)")
			if c.ui != nil {
				c.ui.NotifyError("AI cleanup cancelled. Raw transcript pasted.")
			}
		default:
			Logf("cleanup failed (raw text delivered): %v", err)
			if c.ui != nil {
				c.ui.NotifyError("AI cleanup failed: " + llm.DescribeError(err) + ". Raw transcript pasted.")
			}
		}
	}
	if corrected := applyDictionary(text); corrected != text {
		Logf("dictionary applied")
		text = corrected
	}

	saveDictationHistory(rawText, text, startedAt, duration)

	if c.ui == nil {
		c.endSession()
		return
	}
	prev, err := c.ui.ClipboardGet()
	if err != nil {
		c.fail("clipboard read: " + err.Error())
		return
	}
	if err := c.ui.ClipboardSet(text); err != nil {
		c.fail("clipboard set: " + err.Error())
		return
	}

	// On non-Hyprland desktops the bar may take focus when it maps. Hide it
	// before the paste chord so the compositor restores focus to the
	// destination first. Hyprland keeps the plain fallback unfocused without
	// click-through via its window rule, and layer-shell uses keyboard NONE.
	if env := platform.Detect(); env.Desktop != "Hyprland" {
		c.ui.Hide()
		Logf("bar hidden before paste (non-Hyprland focus handback)")
		c.sleep(c.hideBeforePasteHold)
	}

	c.sleep(c.graceFn())

	focus := c.logFocusedWindow("before paste")
	term := c.isTerminal(focus.Class)
	if err := c.sendPasteChord(term); err != nil {
		c.fail("paste: " + err.Error() + " - transcript is on your clipboard")
		return
	}
	c.scheduleClipboardAfterlife(prev, text)

	c.setPhase(phaseDone)
	c.emit("done", map[string]string{"text": text, "pasted": "pasted"})
	Logf("delivered ok (chord terminal=%v)", term)
	c.sleep(c.doneHold)
	c.endSession()
}

func (c *Controller) scheduleClipboardAfterlife(prev, transcript string) {
	go func() {
		c.sleep(c.clipboardAfterlifeTTL)
		if c.ui != nil {
			_ = c.ui.ClipboardSet(prev)
		}
		if c.deleteCliphistEntry != nil {
			c.deleteCliphistEntry(transcript)
		}
	}()
}

func (c *Controller) endSession() {
	c.mu.Lock()
	c.stream = nil
	c.sess = nil
	c.streamSess = nil
	c.busy = false
	c.phase = phaseIdle
	c.mu.Unlock()
	keepVisible := barKeepVisibleWhenIdle()
	if c.ui != nil {
		if keepVisible {
			c.ui.Show()
		} else {
			c.ui.Hide()
		}
		c.logFocusedWindow("after idle visibility")
		go func() {
			c.sleep(c.hideLogDelay)
			c.logFocusedWindow("after idle visibility +80ms")
		}()
	}
	c.setPhase(phaseIdle)
	if keepVisible {
		Logf("session ended, idle (bar visible)")
	} else {
		Logf("session ended, idle (bar hidden)")
	}
}

func (c *Controller) fail(msg string) {
	Logf("FAIL: %s", msg)
	c.emit("done", map[string]string{"text": "", "pasted": "false", "error": msg})
	if c.ui != nil {
		c.ui.NotifyError(msg)
	}
	c.sleep(c.failHold)
	c.endSession()
}
