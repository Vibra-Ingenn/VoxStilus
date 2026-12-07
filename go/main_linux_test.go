//go:build linux

package main

import (
	"bytes"
	"encoding/binary"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

func TestResolveKeyCode(t *testing.T) {
	if resolveKeyCode("KEY_RIGHTALT") != 100 {
		t.Fatalf("expected 100 for KEY_RIGHTALT")
	}
	if resolveKeyCode("RIGHTALT") != 100 {
		t.Fatalf("expected 100 for RIGHTALT")
	}
}

func TestUInputSequenceAndLayout(t *testing.T) {
	guiSteps := buildPasteKeySteps(false)
	if len(guiSteps) != 4 || guiSteps[0] != (keyAction{uinputKeyLeftCtrl, true}) || guiSteps[3] != (keyAction{uinputKeyLeftCtrl, false}) {
		t.Fatalf("unexpected GUI paste key sequence: %#v", guiSteps)
	}
	termSteps := buildPasteKeySteps(true)
	if len(termSteps) != 6 || termSteps[1] != (keyAction{uinputKeyLeftShift, true}) || termSteps[4] != (keyAction{uinputKeyLeftShift, false}) || termSteps[5] != (keyAction{uinputKeyLeftCtrl, false}) {
		t.Fatalf("unexpected terminal paste key sequence: %#v", termSteps)
	}
	ev := encodeInputEvent(uinputEvKey, uinputKeyLeftCtrl, 1)
	if len(ev) != 24 || binary.LittleEndian.Uint16(ev[16:18]) != uinputEvKey || binary.LittleEndian.Uint16(ev[18:20]) != uinputKeyLeftCtrl || binary.LittleEndian.Uint32(ev[20:24]) != 1 {
		t.Fatalf("unexpected input_event wire bytes: %x", ev)
	}
	setup := encodeUInputSetup("voxstilus-uinput")
	if len(setup) != 92 || !bytes.HasPrefix(setup[8:], []byte("voxstilus-uinput\x00")) {
		t.Fatalf("unexpected uinput_setup buffer")
	}
}

func TestWaylandWireFramingAndMimeFilter(t *testing.T) {
	bind := wlRegistryBindPayload(42, "zwlr_data_control_manager_v1", 2, 7)
	// name(4) + strLen(4) + "zwlr_data_control_manager_v1\0"(29 padded->32) + ver(4) + id(4) = 48
	if len(bind) != 48 {
		t.Fatalf("expected 48-byte bind payload, got %d", len(bind))
	}
	if binary.LittleEndian.Uint32(bind[0:4]) != 42 {
		t.Fatalf("expected global name 42")
	}
	iface, adv, ok := wlParseString(bind[4:])
	if !ok || iface != "zwlr_data_control_manager_v1" || adv != 36 {
		t.Fatalf("wlParseString got (%q, %d, %v)", iface, adv, ok)
	}
	if binary.LittleEndian.Uint32(bind[4+adv:8+adv]) != 2 || binary.LittleEndian.Uint32(bind[8+adv:12+adv]) != 7 {
		t.Fatalf("version/new_id mismatch in bind payload")
	}

	frame := wlBuildFrame(7, 1, []byte{1, 2, 3, 4})
	if binary.LittleEndian.Uint32(frame[0:4]) != 7 || binary.LittleEndian.Uint32(frame[4:8]) != (uint32(12)<<16|1) {
		t.Fatalf("unexpected frame header: %x", frame[:8])
	}

	if isSnapshotableMime("TARGETS") || isSnapshotableMime("SAVE_TARGETS") {
		t.Fatalf("expected X11 meta targets to be skipped during snapshot")
	}
	if !isSnapshotableMime("text/plain;charset=utf-8") || !isSnapshotableMime("image/png") || !isSnapshotableMime("UTF8_STRING") {
		t.Fatalf("expected standard MIME and UTF8_STRING to be snapshotable")
	}

	src := &activeClipSource{
		id:         99,
		byMime:     map[string][]byte{"text/plain;charset=utf-8": []byte("hello")},
		consumedCh: make(chan struct{}),
	}
	if got, ok := src.lookupMime("text/plain; charset=utf-8"); !ok || string(got) != "hello" {
		t.Fatalf("expected fuzzy text/plain mime lookup to succeed, got (%q, %v)", string(got), ok)
	}
	src.markConsumed()
	clip := newWaylandClipboard()
	clip.sources[99] = src
	if !clip.WaitConsumed(99, 50*time.Millisecond) {
		t.Fatalf("expected WaitConsumed to return true after markConsumed")
	}
}

func TestLiveWaylandClipboardRoundtrip(t *testing.T) {
	if os.Getenv("VOXSTILUS_LIVE_WAYLAND_TEST") != "1" {
		t.Skip("set VOXSTILUS_LIVE_WAYLAND_TEST=1 to run live compositor clipboard test")
	}
	clip := newWaylandClipboard()
	if err := clip.EnsureConnected(); err != nil {
		t.Fatalf("EnsureConnected failed: %v", err)
	}
	defer clip.Close()

	origSnap, err := clip.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	if len(origSnap) > 0 {
		defer func() {
			// Restore original text synchronously via wl-copy so short-lived test process exit doesn't drop offer.
			for _, e := range origSnap {
				if e.Mime == "text/plain;charset=utf-8" || e.Mime == "text/plain" {
					cmd := exec.Command("wl-copy")
					cmd.Stdin = bytes.NewReader(e.Data)
					_ = cmd.Run()
					break
				}
			}
		}()
	}

	const probe = "voxstilus-live-wayland-clipboard-probe"
	srcID, err := clip.SetText(probe)
	if err != nil {
		t.Fatalf("SetText failed: %v", err)
	}
	if clip.WasCancelled(srcID) {
		t.Fatalf("source unexpectedly marked cancelled")
	}

	out, err := exec.Command("wl-paste", "--no-newline").Output()
	if err != nil {
		t.Fatalf("wl-paste failed reading from pure-Go data-control source: %v", err)
	}
	if string(out) != probe {
		t.Fatalf("wl-paste got %q, want %q", string(out), probe)
	}

	// Verify SetEntries restores multi-MIME entries cleanly back onto compositor.
	if len(origSnap) > 0 {
		restSrc, err := clip.SetEntries(origSnap)
		if err != nil {
			t.Fatalf("SetEntries restore failed: %v", err)
		}
		if clip.WasCancelled(restSrc) {
			t.Fatalf("restored source unexpectedly marked cancelled")
		}
		if !clip.WasCancelled(srcID) {
			t.Fatalf("expected temporary probe source %d to be cancelled after restore", srcID)
		}
	}
}

func TestClipboardManagerPrefetchDoesNotPrematurelyConsume(t *testing.T) {
	clip := newWaylandClipboard()
	srcID := uint32(77)
	src := &activeClipSource{
		id:        srcID,
		temporary: true,
		entries: []ClipboardEntry{
			{Mime: "x-kde-passwordManagerHint", Data: []byte("secret")},
			{Mime: "text/plain;charset=utf-8", Data: []byte("dictated words")},
		},
		byMime: map[string][]byte{
			"x-kde-passwordManagerHint": []byte("secret"),
			"text/plain;charset=utf-8":  []byte("dictated words"),
		},
		consumedCh: make(chan struct{}),
	}
	clip.stateMu.Lock()
	clip.sources[srcID] = src
	clip.latestOwnSrc = srcID
	clip.stateMu.Unlock()

	if !clip.IsOwnTemporarySelection() {
		t.Fatalf("expected IsOwnTemporarySelection() to be true")
	}

	// Simulate eager clipboard manager (e.g. dms) reading text/plain BEFORE ArmConsumption.
	var noFDs []int
	clip.dispatchEvent(srcID, dcSrcEvtSend, wlStringPayload("text/plain;charset=utf-8"), &noFDs)
	if clip.WaitConsumed(srcID, 30*time.Millisecond) {
		t.Fatalf("pre-arm background read must NOT mark clipboard as consumed")
	}

	// Arm right before Ctrl+V, then simulate a metadata hint read — still must NOT count.
	clip.ArmConsumption(srcID)
	clip.dispatchEvent(srcID, dcSrcEvtSend, wlStringPayload("x-kde-passwordManagerHint"), &noFDs)
	if clip.WaitConsumed(srcID, 30*time.Millisecond) {
		t.Fatalf("metadata hint MIME read must NOT mark clipboard as consumed")
	}

	// Simulate slow chat app reading text/plain at 320ms (> old 250ms window) and a follow-up MIME at 380ms.
	start := time.Now()
	go func() {
		time.Sleep(320 * time.Millisecond)
		var fds1 []int
		clip.dispatchEvent(srcID, dcSrcEvtSend, wlStringPayload("text/plain;charset=utf-8"), &fds1)
		time.Sleep(60 * time.Millisecond)
		var fds2 []int
		clip.dispatchEvent(srcID, dcSrcEvtSend, wlStringPayload("text/plain"), &fds2)
	}()

	if !clip.WaitConsumedAndSettled(srcID, 1200*time.Millisecond, 120*time.Millisecond, 900*time.Millisecond) {
		t.Fatalf("expected WaitConsumedAndSettled to succeed after target reads")
	}
	elapsed := time.Since(start)
	if elapsed < 460*time.Millisecond {
		t.Fatalf("WaitConsumedAndSettled returned too early (%v); expected >= 460ms after 380ms read + 120ms quiet", elapsed)
	}
}

func mockWlWriteMsg(conn *net.UnixConn, objID uint32, op uint16, payload []byte, fds ...int) error {
	frame := wlBuildFrame(objID, op, payload)
	var oob []byte
	if len(fds) > 0 {
		oob = syscall.UnixRights(fds...)
	}
	_, _, err := conn.WriteMsgUnix(frame, oob, nil)
	return err
}

func TestMockWaylandSocketTemporaryPasteAndRestore(t *testing.T) {
	tmpDir := t.TempDir()
	t.Setenv("XDG_RUNTIME_DIR", tmpDir)
	t.Setenv("WAYLAND_DISPLAY", "wayland-test-0")

	sockPath := filepath.Join(tmpDir, "wayland-test-0")
	ln, err := net.ListenUnix("unix", &net.UnixAddr{Name: sockPath, Net: "unix"})
	if err != nil {
		t.Fatalf("ListenUnix: %v", err)
	}
	defer ln.Close()

	const (
		origClipText = "OLD_CLIPBOARD_SECRET_DATA"
		dictatedText = "Hello dictated words from VoxStilus"
	)

	dmsGotCh := make(chan string, 1)
	targetGotCh := make(chan string, 1)
	restoredGotCh := make(chan string, 1)
	serverErrCh := make(chan error, 1)

	readFromSource := func(conn *net.UnixConn, srcID uint32, mime string, outCh chan<- string) {
		rPipe, wPipe, err := os.Pipe()
		if err != nil {
			serverErrCh <- err
			return
		}
		go func() {
			defer rPipe.Close()
			b, _ := io.ReadAll(rPipe)
			outCh <- string(b)
		}()
		err = mockWlWriteMsg(conn, srcID, dcSrcEvtSend, wlStringPayload(mime), int(wPipe.Fd()))
		_ = wPipe.Close()
		if err != nil {
			serverErrCh <- err
		}
	}

	go func() {
		conn, err := ln.AcceptUnix()
		if err != nil {
			return
		}
		defer conn.Close()

		var (
			mgrID      uint32
			devID      uint32
			offerID    uint32 = 0xFF000001
			curSrcID   uint32
			selectStep int
			recvBuf    []byte
			pendingFDs []int
		)
		chunk := make([]byte, 4096)
		oob := make([]byte, 1024)

		for {
			n, oobn, _, _, err := conn.ReadMsgUnix(chunk, oob)
			if oobn > 0 {
				if scms, perr := syscall.ParseSocketControlMessage(oob[:oobn]); perr == nil {
					for _, scm := range scms {
						if fds, ferr := syscall.ParseUnixRights(&scm); ferr == nil {
							pendingFDs = append(pendingFDs, fds...)
						}
					}
				}
			}
			if n > 0 {
				recvBuf = append(recvBuf, chunk[:n]...)
				for len(recvBuf) >= 8 {
					objID := binary.LittleEndian.Uint32(recvBuf[0:4])
					opSize := binary.LittleEndian.Uint32(recvBuf[4:8])
					op := uint16(opSize & 0xFFFF)
					sz := int(opSize >> 16)
					if len(recvBuf) < sz {
						break
					}
					payload := append([]byte(nil), recvBuf[8:sz]...)
					recvBuf = recvBuf[sz:]

					switch {
					case objID == wlDisplayID && op == wlDispGetRegistryOp:
						regID := binary.LittleEndian.Uint32(payload[0:4])
						_ = mockWlWriteMsg(conn, regID, 0, wlRegistryBindPayload(1, "wl_seat", 1, 0)[:len(wlRegistryBindPayload(1, "wl_seat", 1, 0))-4])
						_ = mockWlWriteMsg(conn, regID, 0, wlRegistryBindPayload(2, "ext_data_control_manager_v1", 1, 0)[:len(wlRegistryBindPayload(2, "ext_data_control_manager_v1", 1, 0))-4])
					case objID == wlDisplayID && op == wlDispSyncOp:
						cbID := binary.LittleEndian.Uint32(payload[0:4])
						var donePayload [4]byte
						_ = mockWlWriteMsg(conn, cbID, 0, donePayload[:])
					case objID == wlRegistryID && op == wlRegistryBindOp:
						name := binary.LittleEndian.Uint32(payload[0:4])
						_, adv, ok := wlParseString(payload[4:])
						if ok && 4+adv+8 <= len(payload) {
							newID := binary.LittleEndian.Uint32(payload[4+adv+4 : 8+adv+4])
							if name == 2 {
								mgrID = newID
							}
						}
					case mgrID != 0 && objID == mgrID && op == dcMgrGetDataDeviceOp:
						devID = binary.LittleEndian.Uint32(payload[0:4])
						var p [4]byte
						binary.LittleEndian.PutUint32(p[:], offerID)
						_ = mockWlWriteMsg(conn, devID, dcDevEvtDataOffer, p[:])
						_ = mockWlWriteMsg(conn, offerID, 0, wlStringPayload("text/plain;charset=utf-8"))
						_ = mockWlWriteMsg(conn, devID, dcDevEvtSelection, p[:])
					case objID == offerID && op == dcOfferReceiveOp:
						if len(pendingFDs) > 0 {
							fd := pendingFDs[0]
							pendingFDs = pendingFDs[1:]
							f := os.NewFile(uintptr(fd), "mock-offer-write")
							_, _ = f.WriteString(origClipText)
							_ = f.Close()
						}
					case devID != 0 && objID == devID && op == dcDevSetSelectionOp:
						newSrcID := binary.LittleEndian.Uint32(payload[0:4])
						if curSrcID != 0 && curSrcID != newSrcID {
							_ = mockWlWriteMsg(conn, curSrcID, dcSrcEvtCancelled, nil)
						}
						curSrcID = newSrcID
						selectStep++
						switch selectStep {
						case 1:
							// Simulate dms immediately reading clipboard on SetTemporaryText before Ctrl+V is armed.
							go readFromSource(conn, curSrcID, "text/plain;charset=utf-8", dmsGotCh)
							// Simulate busy target app reading clipboard 280ms later (past old 250ms restore window).
							srcForTarget := curSrcID
							go func() {
								time.Sleep(280 * time.Millisecond)
								readFromSource(conn, srcForTarget, "text/plain;charset=utf-8", targetGotCh)
							}()
						case 2:
							// Restored user clipboard! Verify server can read back original clipboard.
							srcForRestore := curSrcID
							go readFromSource(conn, srcForRestore, "text/plain;charset=utf-8", restoredGotCh)
						}
					}
				}
			}
			if err != nil {
				return
			}
		}
	}()

	clip := newWaylandClipboard()
	defer clip.Close()

	origSnap, err := clip.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	if len(origSnap) != 1 || string(origSnap[0].Data) != origClipText {
		t.Fatalf("unexpected initial snapshot: %#v", origSnap)
	}

	tempSrcID, err := clip.SetTemporaryText(dictatedText)
	if err != nil {
		t.Fatalf("SetTemporaryText failed: %v", err)
	}

	// dms reads immediately, before ArmConsumption — must NOT satisfy WaitConsumed.
	select {
	case got := <-dmsGotCh:
		if got != dictatedText {
			t.Fatalf("dms read %q, want %q", got, dictatedText)
		}
	case <-time.After(500 * time.Millisecond):
		t.Fatalf("timed out waiting for dms pre-read")
	}
	if clip.WaitConsumed(tempSrcID, 40*time.Millisecond) {
		t.Fatalf("pre-arm dms read falsely triggered WaitConsumed")
	}

	// Now arm right before Ctrl+V and wait for slow target app (280ms).
	clip.ArmConsumption(tempSrcID)
	if !clip.WaitConsumedAndSettled(tempSrcID, 1200*time.Millisecond, 80*time.Millisecond, 600*time.Millisecond) {
		t.Fatalf("WaitConsumedAndSettled timed out waiting for target app")
	}

	select {
	case got := <-targetGotCh:
		if got != dictatedText {
			t.Fatalf("target app read %q instead of %q", got, dictatedText)
		}
	case <-time.After(500 * time.Millisecond):
		t.Fatalf("timed out waiting for target app read")
	}

	restoredID, err := clip.SetEntries(origSnap)
	if err != nil {
		t.Fatalf("SetEntries restore failed: %v", err)
	}
	if restoredID == 0 || !clip.WasCancelled(tempSrcID) {
		t.Fatalf("expected tempSrcID %d cancelled after restore (restoredID=%d)", tempSrcID, restoredID)
	}
	select {
	case got := <-restoredGotCh:
		if got != origClipText {
			t.Fatalf("restored clipboard got %q, want %q", got, origClipText)
		}
	case err := <-serverErrCh:
		t.Fatalf("mock server error: %v", err)
	case <-time.After(500 * time.Millisecond):
		t.Fatalf("timed out waiting for restored clipboard verification")
	}
}
