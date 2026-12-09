// Package scenario runs the prebuilt fault scenarios (docs/SPEC.md §8.5).
// A scenario only changes faults, overrides and environment and narrates each
// step; it never starts a job (jobs come from the management UI or schedule).
// Each scenario is a list of steps driven by Step(); no goroutines.
package scenario

import (
	"fmt"
	"slices"
	"time"

	"ferti/internal/sim/simapi"
	"ferti/pkg/protocol"
)

// Env is everything a scenario may touch. Implemented by the device runtime.
type Env interface {
	Now() time.Time
	FW() simapi.FWState
	Plant() simapi.PlantState
	// SetFault accepts plant faults and runtime faults (net.*, power.*, fw.*).
	SetFault(name string, on bool, params map[string]any) error
	SetOverride(point string, v *float64) error
	ClearAll() // every fault and override off
	// Narrate logs one step to the hub log (source "scenario"), in Vietnamese.
	Narrate(msg string)
}

// BufferLener is optional: an Env that implements it lets net_loss narrate
// the SD buffer count growing and draining.
type BufferLener interface{ BufferLen() int }

const (
	waitJobMsg  = "Đang chờ job chạy — bấm Chạy ngay trên UI quản lý hoặc 'Yêu cầu server chạy ngay'"
	waitJobMax  = 20 * time.Minute
	netDownS    = 60
	powerDownS  = 5
	clogRampDur = 20 * time.Second
	clogMaxPct  = 70.0
	estopHold   = 5 * time.Second
	e8LostHold  = 20 * time.Second
	flowHighLpm = 11.0
)

// step: say on entry, do once on entry, tick every Step, advance when until()
// holds (or after `after` if until is nil). A timeout ends the scenario with a warning.
type step struct {
	say     func(r *Runner) string
	do      func(r *Runner) error
	tick    func(r *Runner)
	until   func(r *Runner) bool
	after   time.Duration
	timeout time.Duration
	fail    string // narration on timeout
}

type Runner struct {
	name      string
	env       Env
	steps     []step
	i         int
	entered   bool
	stepAt    time.Time
	startedAt time.Time
	narration string
	done      bool
	// captured while running
	zone, pair int
	jobID      string
	lastNote   time.Time
}

// Start validates name (simapi.Sc*). ScClear calls env.ClearAll and returns a finished runner.
func Start(name string, env Env) (*Runner, error) {
	r := &Runner{name: name, env: env, startedAt: env.Now()}
	if name == simapi.ScClear {
		env.ClearAll()
		r.steps = []step{{}}
		r.narrate("Đã xoá mọi lỗi và giá trị ghi đè — giàn châm về mô phỏng bình thường. Nếu cụm đang khóa lỗi, bấm Reset lỗi.")
		r.done = true
		return r, nil
	}
	build, ok := scripts[name]
	if !ok {
		return nil, fmt.Errorf("scenario: unknown %q", name)
	}
	r.steps = build()
	return r, nil
}

// Step advances the scenario; call it every device-loop tick (also during a simulated power loss). No goroutines.
func (r *Runner) Step() {
	for !r.done { // several instant steps may pass in one tick
		st := r.steps[r.i]
		now := r.env.Now()
		if !r.entered {
			r.entered, r.stepAt = true, now
			if st.say != nil {
				if msg := st.say(r); msg != "" {
					r.narrate(msg)
				}
			}
			if st.do != nil {
				if err := st.do(r); err != nil {
					r.finish("⚠ Không tiêm được lỗi: " + err.Error())
					return
				}
			}
		}
		if st.tick != nil {
			st.tick(r)
		}
		el := now.Sub(r.stepAt)
		switch {
		case st.until != nil && st.until(r), st.until == nil && el >= st.after:
			r.i++
			r.entered = false
			if r.i == len(r.steps) {
				r.done = true
				return
			}
			continue
		case st.timeout > 0 && el >= st.timeout:
			msg := st.fail
			if msg == "" {
				msg = "không đạt kết quả mong đợi"
			}
			r.finish(fmt.Sprintf("⚠ Hết %ds: %s. Kết thúc kịch bản.", int(st.timeout.Seconds()), msg))
		}
		return
	}
}

func (r *Runner) State() simapi.ScenarioState {
	return simapi.ScenarioState{Name: r.name, Step: min(r.i+1, len(r.steps)), Steps: len(r.steps),
		Narration: r.narration, StartedAt: protocol.T(r.startedAt), Done: r.done}
}

func (r *Runner) Done() bool { return r.done }

// Cancel stops the scenario; the faults it injected stay until cleared.
func (r *Runner) Cancel() {
	if !r.done {
		r.finish("Đã huỷ kịch bản. Lỗi đã tiêm vẫn giữ — chạy 'Xoá lỗi' (clear) để gỡ.")
	}
}

func (r *Runner) finish(msg string) {
	r.narrate(msg)
	r.done = true
}

func (r *Runner) narrate(msg string) {
	r.narration = msg
	if len(r.steps) > 1 {
		msg = fmt.Sprintf("[%s %d/%d] %s", r.name, min(r.i+1, len(r.steps)), len(r.steps), msg)
	}
	r.env.Narrate(msg)
}

// ---------- building blocks ----------

func say(s string) func(*Runner) string { return func(*Runner) string { return s } }

func sayf(format string, args ...func(r *Runner) any) func(*Runner) string {
	return func(r *Runner) string {
		vals := make([]any, len(args))
		for i, a := range args {
			vals[i] = a(r)
		}
		return fmt.Sprintf(format, vals...)
	}
}

func fault(name string, on bool, params map[string]any) func(*Runner) error {
	return func(r *Runner) error { return r.env.SetFault(name, on, params) }
}

func latched(r *Runner) bool { return r.env.FW().Fault != nil }

func warned(code string) func(*Runner) bool {
	return func(r *Runner) bool { return slices.Contains(r.env.FW().Warnings, code) }
}

func jobGone(r *Runner) bool { return r.env.FW().Job == nil }

var pumpPhase = []protocol.State{protocol.StatePreWater, protocol.StateDosing, protocol.StateFlush}

// waitJob waits for a running job in one of the states, capturing zone/pair.
func waitJob(states ...protocol.State) step {
	ok := func(r *Runner) bool {
		fw := r.env.FW()
		if fw.Job == nil || fw.Fault != nil || !slices.Contains(states, fw.State) {
			return false
		}
		r.zone, r.pair, r.jobID = fw.Job.Greenhouse, fw.Job.DosingPair, fw.Job.JobID
		return true
	}
	return step{
		say: func(r *Runner) string {
			if ok(r) {
				return ""
			}
			return waitJobMsg
		},
		until: ok, timeout: waitJobMax, fail: "không có job nào chạy",
	}
}

func pressure(r *Runner) any {
	if p := r.env.FW().Readings.PressureBar; p != nil {
		return fmt.Sprintf("%.2f bar", *p)
	}
	return "không đọc được"
}

func ec(r *Runner) any {
	if v := r.env.FW().Readings.EC; v != nil {
		return fmt.Sprintf("%.2f mS/cm", *v)
	}
	return "không đọc được"
}

func faultCode(r *Runner) any {
	if f := r.env.FW().Fault; f != nil {
		return f.Code
	}
	return "—"
}

func zone(r *Runner) any  { return r.zone }
func pair(r *Runner) any  { return r.pair }
func jobID(r *Runner) any { return r.jobID }

func bufferLen(r *Runner) (int, bool) {
	if b, ok := r.env.(BufferLener); ok {
		return b.BufferLen(), true
	}
	return 0, false
}

// tanksOf returns the two suction lines/tanks of pair k.
func tanksOf(k int) (int, int) { return 2*k - 1, 2 * k }

// ---------- the scripts (docs/SPEC.md §8.5, same order) ----------

var scripts = map[string]func() []step{
	simapi.ScOverpressure: func() []step {
		return []step{
			waitJob(pumpPhase...),
			{say: sayf("Van nhà màng %d đang mở bị kẹt đóng — bơm đang chạy vào đường ra bị chặn.", zone),
				do: func(r *Runner) error {
					return r.env.SetFault(fmt.Sprintf(simapi.FaultZoneStuckClosed, r.zone), true, nil)
				}},
			{say: say("Áp sau bơm tăng nhanh về áp đóng 6 bar; chờ công tắc áp cơ (4.5 bar) hoặc firmware (> 4.0 bar trong 400 ms) cắt bơm…"),
				until: func(r *Runner) bool { return !r.env.Plant().Pump.Contactor && latched(r) }, timeout: 5 * time.Second,
				fail: "bơm chưa bị cắt"},
			{say: sayf("Bơm đã cắt, lỗi %s (áp %s). Cụm khóa đến khi Reset lỗi; van nhà màng %d vẫn kẹt — chạy 'Xoá lỗi' rồi Reset.", faultCode, pressure, zone)},
		}
	},
	simapi.ScPressureOpenWire: func() []step {
		return []step{
			{say: say("Đứt dây cảm biến áp sau bơm (A3 về 0 mA)."), do: fault(simapi.FaultPressureOpenWire, true, nil)},
			{say: say("Chờ firmware phát hiện tín hiệu < 3.6 mA…"),
				until: func(r *Runner) bool { return latched(r) || warned(protocol.AlarmPressureSensor)(r) }, timeout: 3 * time.Second,
				fail: "firmware chưa phát hiện cảm biến hỏng"},
			{say: func(r *Runner) string {
				if latched(r) {
					return fmt.Sprintf("Đang chạy nên firmware chuyển FAULT (%s): bơm cắt, cụm khóa. Nối lại dây ('Xoá lỗi') rồi Reset.", faultCode(r))
				}
				return "Đang nghỉ nên chỉ cảnh báo pressure_sensor_fault; PRECHECK sẽ từ chối mọi job (sensor_fault) cho đến khi nối lại dây."
			}},
		}
	},
	simapi.ScTankEmpty: func() []step {
		return []step{
			waitJob(protocol.StateDosing),
			{say: func(r *Runner) string {
				a, b := tanksOf(r.pair)
				return fmt.Sprintf("Đang châm cặp %d: bồn %d và %d cạn — venturi hút khí, dung dịch không vào ống chính.", r.pair, a, b)
			}, do: func(r *Runner) error {
				a, b := tanksOf(r.pair)
				if err := r.env.SetFault(fmt.Sprintf(simapi.FaultTankEmpty, a), true, nil); err != nil {
					return err
				}
				return r.env.SetFault(fmt.Sprintf(simapi.FaultTankEmpty, b), true, nil)
			}},
			{say: say("EC không tăng; chờ firmware kiểm tra sau t_ec_rise (30 s từ lúc vào DOSING)…"),
				until: func(r *Runner) bool {
					return warned(protocol.AlarmECNoRise)(r) || warned(protocol.AlarmECOutOfRange)(r) || jobGone(r) || r.env.FW().State != protocol.StateDosing
				},
				timeout: 2 * time.Minute, fail: "không có cảnh báo ec_no_rise"},
			{say: func(r *Runner) string {
				switch {
				case warned(protocol.AlarmECNoRise)(r):
					return fmt.Sprintf("Cảnh báo ec_no_rise: \"nghi bồn cạn hoặc tắc lọc\" (EC %s). Job vẫn chạy tiếp; châm lại bồn bằng 'Xoá lỗi'.", ec(r))
				case warned(protocol.AlarmECOutOfRange)(r):
					return fmt.Sprintf("EC %s nằm dưới ec_min quá t_ec (15 s) nên cảnh báo ec_out_of_range đến trước ec_no_rise (30 s); stop_on_ec thì đã chuyển FLUSH. Châm lại bồn bằng 'Xoá lỗi'.", ec(r))
				}
				return "Job rời DOSING trước t_ec_rise (dose_s < 30 s) nên firmware không kiểm tra EC; dùng công thức có dose_s ≥ 30 s."
			}},
		}
	},
	simapi.ScFilterClog: func() []step {
		return []step{
			waitJob(pumpPhase...),
			{say: say("Lọc đĩa tắc dần 0 → 70 % trong 20 s: áp và lưu lượng chính giảm theo."),
				tick: func(r *Runner) {
					pct := clogMaxPct * min(1, r.env.Now().Sub(r.stepAt).Seconds()/clogRampDur.Seconds())
					_ = r.env.SetFault(simapi.FaultFilterClog, true, map[string]any{"pct": pct})
					if r.env.Now().Sub(r.lastNote) >= 5*time.Second {
						r.lastNote = r.env.Now()
						r.narrate(fmt.Sprintf("Tắc lọc %.0f %%, áp %s.", pct, pressure(r)))
					}
				},
				after: clogRampDur},
			{say: say("Áp đã dưới P_min (1.0 bar); chờ firmware báo thấp áp sau t_low (5 s)…"),
				until: func(r *Runner) bool { return latched(r) || jobGone(r) }, timeout: 30 * time.Second, fail: "chưa có lỗi thấp áp"},
			{say: func(r *Runner) string {
				if latched(r) {
					return fmt.Sprintf("FAULT %s: bơm cắt, cụm khóa. Vệ sinh lọc ('Xoá lỗi') rồi Reset.", faultCode(r))
				}
				return "Job kết thúc trước khi đủ t_low; tắc lọc vẫn giữ — job sau sẽ báo thấp áp."
			}},
		}
	},
	simapi.ScNetLoss: func() []step {
		return []step{
			waitJob(append([]protocol.State{protocol.StateOpenZone, protocol.StatePumpStart}, pumpPhase...)...),
			{say: say("Mất mạng 60 s giữa job: thiết bị vẫn chạy job theo tham số đã nhận, telemetry/event ghi vào thẻ SD."),
				do: fault(simapi.FaultNetDown, true, map[string]any{"seconds": float64(netDownS)})},
			{tick: func(r *Runner) {
				if r.env.Now().Sub(r.lastNote) >= 15*time.Second {
					r.lastNote = r.env.Now()
					if n, ok := bufferLen(r); ok {
						r.narrate(fmt.Sprintf("Đang mất mạng — bộ đệm SD: %d bản tin, bước %s.", n, r.env.FW().State))
					} else {
						r.narrate(fmt.Sprintf("Đang mất mạng — bước %s.", r.env.FW().State))
					}
				}
			}, after: netDownS * time.Second},
			{say: func(r *Runner) string {
				n, _ := bufferLen(r)
				return fmt.Sprintf("Có mạng lại — gửi bù %d bản tin theo thứ tự (replayed: true)…", n)
			}, until: func(r *Runner) bool {
				n, ok := bufferLen(r)
				return ok && n == 0 || !ok && r.env.Now().Sub(r.stepAt) >= 5*time.Second
			}, timeout: time.Minute, fail: "bộ đệm chưa gửi bù xong"},
			{say: say("Bộ đệm về 0: server đã nhận đủ dữ liệu, biểu đồ không có lỗ, không trùng seq.")},
		}
	},
	simapi.ScPowerLoss: func() []step {
		return []step{
			waitJob(pumpPhase...),
			{say: sayf("Mất điện 5 s giữa job %s: mọi relay rơi, bơm dừng.", jobID),
				do: fault(simapi.FaultPowerLoss, true, map[string]any{"seconds": float64(powerDownS)})},
			{after: (powerDownS + 1) * time.Second},
			{say: say("Có điện lại — firmware khởi động, đọc flash…"),
				until: func(r *Runner) bool {
					fw := r.env.FW()
					return fw.BootReason == protocol.BootPowerLoss && fw.Job == nil
				}, timeout: 15 * time.Second, fail: "thiết bị chưa khởi động lại"},
			{say: sayf("Khởi động với reason power_loss: relay đều OFF, job %s thành interrupted và không tự chạy lại.", jobID)},
		}
	},
	simapi.ScContactorStuck: func() []step {
		return []step{
			waitJob(pumpPhase...),
			{say: say("Contactor bơm bị dính tiếp điểm. Khi R6 còn bật thì chưa thấy lệch; firmware sẽ phát hiện lúc tắt bơm (cuối FLUSH)."),
				do: fault(simapi.FaultContactorStuckOn, true, nil)},
			{say: say("Chờ firmware tắt R6 và thấy DI1 vẫn báo bơm chạy (lệch > 1 s)…"),
				until: latched, timeout: waitJobMax, fail: "chưa phát hiện contactor lệch"},
			{say: sayf("FAULT %s: bơm vẫn quay vì contactor dính — firmware giữ van nhà màng mở để không bơm vào đường ra đóng. Cắt aptomat, thay contactor ('Xoá lỗi') rồi Reset.", faultCode)},
		}
	},
	simapi.ScThermalTrip: func() []step {
		return []step{
			waitJob(pumpPhase...),
			{say: say("Rơ-le nhiệt bơm nhảy: mạch an toàn hở, cuộn contactor mất điện."), do: fault(simapi.FaultThermalTrip, true, nil)},
			{until: latched, timeout: 3 * time.Second, fail: "firmware chưa báo lỗi"},
			{say: sayf("FAULT %s: bơm dừng, cụm khóa. Reset rơ-le nhiệt tại tủ ('Xoá lỗi') rồi Reset lỗi.", faultCode)},
		}
	},
	simapi.ScEStop: func() []step {
		return []step{
			waitJob(pumpPhase...),
			{say: say("Nhấn nút dừng khẩn: mạch an toàn hở, bơm dừng ngay cả khi firmware không phản ứng."), do: fault(simapi.FaultEStop, true, nil)},
			{until: latched, timeout: 3 * time.Second, fail: "firmware chưa báo lỗi"},
			{say: sayf("FAULT %s: cụm khóa. Giữ nút 5 s…", faultCode), after: estopHold},
			{say: say("Đã nhả dừng khẩn — cụm vẫn khóa cho đến khi bấm Reset lỗi (UI quản lý hoặc nút reset tại tủ)."),
				do: fault(simapi.FaultEStop, false, nil)},
		}
	},
	simapi.ScECHigh: func() []step {
		return []step{
			waitJob(protocol.StateDosing),
			{say: func(r *Runner) string {
				a, b := tanksOf(r.pair)
				return fmt.Sprintf("Bồn quá đặc: mở hết lưu lượng kế đường %d và %d (11 L/phút) — EC tăng vượt ngưỡng công thức.", a, b)
			}, do: func(r *Runner) error {
				a, b := tanksOf(r.pair)
				v := flowHighLpm
				if err := r.env.SetOverride(fmt.Sprintf(simapi.PointFlowFmt, a), &v); err != nil {
					return err
				}
				return r.env.SetOverride(fmt.Sprintf(simapi.PointFlowFmt, b), &v)
			}},
			{say: func(r *Runner) string {
				if j := r.env.FW().Job; j != nil && j.ECMax == nil {
					return "Công thức không đặt ec_max nên firmware không cảnh báo; chỉ thấy EC tăng cao."
				}
				return "Chờ EC vượt ec_max liên tục t_ec (15 s)…"
			}, until: func(r *Runner) bool {
				j := r.env.FW().Job
				return warned(protocol.AlarmECOutOfRange)(r) || j == nil || j.ECMax == nil || r.env.FW().State != protocol.StateDosing
			}, timeout: time.Minute, fail: "không có cảnh báo ec_out_of_range"},
			{say: func(r *Runner) string {
				fw := r.env.FW()
				switch {
				case !slices.Contains(fw.Warnings, protocol.AlarmECOutOfRange):
					return fmt.Sprintf("EC %s; không có cảnh báo (công thức không đặt ngưỡng hoặc job đã rời DOSING).", ec(r))
				case fw.State == protocol.StateFlush:
					return fmt.Sprintf("Cảnh báo ec_out_of_range (EC %s); công thức bật stop_on_ec nên chuyển FLUSH sớm. 'Xoá lỗi' để trả lưu lượng kế về 3 L/phút.", ec(r))
				}
				return fmt.Sprintf("Cảnh báo ec_out_of_range (EC %s); stop_on_ec tắt nên vẫn châm tiếp. 'Xoá lỗi' để trả lưu lượng kế về 3 L/phút.", ec(r))
			}},
		}
	},
	simapi.ScRS485E8Lost: func() []step {
		return []step{
			waitJob(protocol.StateDosing),
			{say: say("Mất RS485 tới E8 khi đang châm: firmware không ghi được relay cặp thuốc."), do: fault(simapi.FaultRS485E8, true, nil)},
			{say: say("Chờ firmware tắt cặp thuốc, cảnh báo và chuyển FLUSH…"),
				until: func(r *Runner) bool { return r.env.FW().State != protocol.StateDosing }, timeout: 5 * time.Second,
				fail: "firmware chưa chuyển FLUSH"},
			{say: func(r *Runner) string {
				return fmt.Sprintf("Bước %s, cảnh báo rs485_e8_lost; E8 tự nhả relay sau 1 s mất liên lạc. Phần còn lại của job chạy bình thường. Khôi phục sau 20 s…", r.env.FW().State)
			}, after: e8LostHold},
			{say: say("Đã khôi phục RS485 tới E8."), do: fault(simapi.FaultRS485E8, false, nil),
				until: func(r *Runner) bool { return !warned(protocol.AlarmRS485E8)(r) }, timeout: 5 * time.Second, fail: "cảnh báo chưa tự xoá"},
			{say: say("Cảnh báo rs485_e8_lost đã tự xoá; cụm sẵn sàng chạy job tiếp.")},
		}
	},
}
