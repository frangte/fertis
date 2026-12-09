# Prompt: Nền tảng IoT châm phân nhà màng — Giai đoạn 1

> Bản gốc yêu cầu (nguồn sự thật nghiệp vụ). Hợp đồng kỹ thuật đã chốt nằm ở `docs/mqtt-protocol.md`, `docs/api.md`, `docs/hub-protocol.md`; quyết định bổ sung ở `docs/DECISIONS.md`.

## 0. Vai trò và cách làm việc

Bạn là kỹ sư full-stack/IoT. Nhiệm vụ: dựng từ đầu một monorepo gồm **MQTT broker (EMQX), backend Go, UI quản lý cho nhà vườn (React), và simulator thiết bị (`simdevice`, Go + HTML/CSS + three.js)**. Chưa có thiết bị thật, nên simulator phải thay thế được thiết bị thật một cách trung thực: cùng giao thức MQTT, cùng logic an toàn, cùng sơ đồ IO.

Quy tắc làm việc:
- Làm theo thứ tự milestone ở mục 12. Hết mỗi milestone: chạy test, chạy thử, commit, ghi tóm tắt vào `docs/PROGRESS.md`.
- Mọi quyết định thiết kế không có trong prompt này ghi vào `docs/DECISIONS.md` (một dòng lý do cho mỗi quyết định).
- Giao thức MQTT ở mục 7 là hợp đồng giữa thiết bị và server. Không đổi tên topic/trường mà không cập nhật `docs/mqtt-protocol.md` và cả hai phía.
- Code, tên biến, commit message bằng tiếng Anh. Giao diện người dùng bằng tiếng Việt, chuẩn bị sẵn i18n.
- Không hỏi lại những điểm đã chốt dưới đây. Gặp điểm thật sự mơ hồ: chọn phương án an toàn hơn, ghi vào `DECISIONS.md`, làm tiếp.

## 1. Bối cảnh nghiệp vụ

- Một **trang trại** có 5–100 nhà màng, chia thành **cụm**. Mỗi cụm có tối đa 5 nhà màng (cấu hình được ít hơn) và một **giàn châm** dùng chung.
- Mỗi giàn châm có: 1 bơm chính, lọc đĩa, cảm biến áp sau bơm, đầu dò EC và pH trên ống chính, 2 bộ hút venturi (thuốc 1, thuốc 2), 10 đường hút thuốc từ bồn (mỗi đường: van tay → lọc → lưu lượng kế dạng phao → van điện từ 24VDC thường đóng), và 5 van nhà màng trên đường ra.
- 10 van thuốc chia 5 cặp. Mỗi cặp = 1 van thuốc 1 + 1 van thuốc 2, đấu song song trên một relay. Mở một cặp thì venturi hút đồng thời 2 loại thuốc vào dòng nước. Tỉ lệ pha chỉnh tay trên lưu lượng kế; hệ thống không tự điều tỉ lệ.
- Một lần châm (job) = 1 nhà màng + 1 công thức (công thức chọn cặp van thuốc nào và thời lượng các bước).
- Lịch châm lên trước trên server; thiết bị tự chạy đúng giờ kể cả khi mất mạng.
- Mục tiêu an toàn số 1: **không để bơm chạy khi đường ra bị đóng** (quá áp, vỡ ống). Quá áp thì dừng bơm tại chỗ, không chờ server.

## 2. Phạm vi giai đoạn 1

Trong phạm vi:
1. EMQX + Postgres/TimescaleDB chạy bằng Docker Compose.
2. Backend Go: nhận dữ liệu, cấp phép thiết bị, lập lịch, cảnh báo trong UI, REST + WebSocket, hook xác thực/ACL cho EMQX.
3. UI quản lý (React): tổng quan trang trại và chi tiết cụm; lịch và công thức; lịch sử job và cảnh báo. Đăng nhập một tài khoản admin.
4. `simdevice`: giả lập đầy đủ một cụm (bộ điều khiển + giàn châm + vật lý đơn giản), UI 3D chung ở cổng 7007, chỉnh giá trị và tiêm lỗi, kịch bản dựng sẵn, bằng chứng đồng bộ realtime.

Ngoài phạm vi (chỉ chừa interface): Telegram/Zalo/SMS, nhiều người dùng và phân quyền, firmware ESP32 thật, OTA thật, cảm biến lưu lượng, báo cáo xuất file.

## 3. Công nghệ và cổng

| Thành phần | Công nghệ | Cổng |
| --- | --- | --- |
| Broker | EMQX 5 (Docker) | 1883 MQTT, 18083 dashboard |
| Database | PostgreSQL 16 + TimescaleDB (Docker) | 5432 |
| Backend | Go 1.22+, `chi`, `pgx/v5`, `sqlc`, `goose`, `eclipse/paho.mqtt.golang`, `coder/websocket`, `log/slog` | 8080 |
| UI quản lý | React 18 + TypeScript + Vite, React Router, TanStack Query, Zustand, ECharts, Tailwind CSS, react-i18next | 5173 (dev) |
| Simulator | Go (cùng module), HTML + CSS + JS thuần, three.js vendored và nhúng bằng `go:embed` (không CDN, không bước build JS) | 7007 (hub UI) |

## 4. Cấu trúc repo

```
ferti/
  go.mod                      # một Go module chung
  docker-compose.yml
  Makefile
  docs/                       # mqtt-protocol.md, DECISIONS.md, PROGRESS.md
  pkg/protocol/               # struct JSON dùng chung cho topic/payload (nguồn sự thật)
  cmd/server/                 # backend
  cmd/simdevice/              # simulator
  internal/server/            # api, ingest, scheduler, alert, store (sqlc), emqxhook, ws
  internal/sim/
    fw/                       # logic firmware: state machine, interlock, lịch, bộ đệm (thuần, test được)
    hal/                      # interface IO + bản giả lập B8 + E8v3 + RS485
    plant/                    # mô hình vật lý giàn châm
    hub/                      # hub UI 7007, kết nối peer
    web/                      # index.html, css, js, vendor/three (go:embed)
  migrations/
  web/                        # UI quản lý React
  scripts/                    # e2e.sh, run-sims.sh
```

## 5. Mô hình thiết bị (một cụm)

### 5.1 Phần cứng giả lập và gán IO

Bộ điều khiển = **KinCony B8** (ESP32-S3: 8 relay, 8 DI cách ly, A1–A2 0–5V, A3–A4 4–20mA, RS485, Ethernet/WiFi, RTC, thẻ SD) + **KinCony E8v3** (8 relay qua RS485 Modbus RTU, mặc định 38400 bps, địa chỉ 1).

| Kênh | Gán cho |
| --- | --- |
| B8 R1–R5 | Van nhà màng 1–5 |
| B8 R6 | Contactor bơm |
| B8 R7 | Còi + đèn đỏ báo lỗi |
| B8 R8 | Dự phòng |
| E8 R1–R5 | Cặp van thuốc 1–5 (cặp k = van 2k−1 thuốc 1 + van 2k thuốc 2) |
| E8 R6–R8 | Dự phòng |
| DI1 | Tiếp điểm phụ contactor (phản hồi bơm chạy) |
| DI2 | Rơ-le nhiệt bơm |
| DI3 | Nút dừng khẩn |
| DI4 | Khóa chế độ Tự động / Tay |
| DI5 | Công tắc áp cơ đã cắt |
| DI6–DI7 | Phao báo cạn bồn (tùy chọn, gán bồn qua config) |
| DI8 | Dự phòng |
| A3 | Áp sau bơm, 4–20 mA ↔ 0–10 bar |
| A4 | Áp sau lọc, 4–20 mA ↔ 0–10 bar (tùy chọn) |
| RS485 | E8v3 (địa chỉ 1), đầu dò EC + pH + nhiệt độ nước (địa chỉ 2) |

Lớp an toàn phần cứng (mô phỏng trong `plant`, độc lập với firmware): cuộn contactor nối tiếp dừng khẩn (NC) → công tắc áp cơ (NC) → rơ-le nhiệt (NC) → R6. Bất kỳ phần tử nào hở là bơm dừng, kể cả khi firmware treo.

### 5.2 Mô hình vật lý (`plant`)

Tick 50 ms, thuần, nhận đồng hồ inject để test. Tham số dưới đây là **giả định mô phỏng**, chỉnh qua file config; giá trị thật chốt sau khảo sát.

- Bơm: khi contactor đóng và không có lỗi, lưu lượng chính tăng lên 40 L/phút trong 1 s.
- Áp sau bơm:
  - 1 van nhà màng mở: về áp vận hành 2.5 bar (nhiễu ±0.03), giảm theo hệ số tắc lọc.
  - Không van nhà màng nào mở (deadhead): tăng về áp đóng 6.0 bar, hằng số thời gian 0.8 s.
  - Bơm tắt: về 0 trong khoảng 2 s nếu đường ra mở; giữ áp nếu đường ra đóng.
- Công tắc áp cơ: cắt khi áp ≥ 4.5 bar, đóng lại khi < 3.5 bar.
- Venturi: chỉ hút khi lưu lượng chính ≥ 20 L/phút. Mỗi đường hút theo điểm đặt lưu lượng kế (mặc định 3 L/phút, chỉnh 0–11), giảm khi áp thấp. Bồn cạn thì hút khí, lưu lượng thuốc về 0.
- Bồn: 10 bồn, 100 L mỗi bồn, mức giảm theo lượng hút. Mỗi bồn có hệ số EC, hệ số pH và màu (để vẽ 3D).
- EC/pH: nước gốc EC 0.3 mS/cm, pH 7.0. Khi châm, giá trị đích = gốc + đóng góp của từng đường theo tỉ lệ lưu lượng hút / lưu lượng chính. Phản hồi bậc 1, τ = 8 s. Nhiệt độ nước 27 °C ±0.5.
- Tín hiệu 4–20 mA: suy từ áp; lỗi đứt dây → 0 mA; chập → 22 mA.
- Contactor phản hồi DI1 trễ 100 ms. Lỗi "kẹt" làm DI1 sai lệch với lệnh.

### 5.3 Logic firmware (`fw`)

Viết như firmware thật: một vòng tick 50 ms, không phụ thuộc chi tiết Go runtime, chỉ đi qua interface `hal`. Mục tiêu: sau này port sang C++ ESP-IDF gần như 1–1.

Chế độ:
- **Tự động:** chạy job theo lịch đã tải hoặc lệnh `run_now`.
- **Tay** (DI4): firmware không điều khiển relay, chỉ giám sát và gửi số đo. Trong UI simulator, các công tắc trên cửa tủ điều khiển trực tiếp relay; lớp an toàn phần cứng vẫn có hiệu lực.
- **Lỗi:** khóa mọi đầu ra, chờ `reset_fault` từ server hoặc nút reset tại tủ.

Trình tự một job (state machine, mỗi bước phát event):
1. `PRECHECK`: thiết bị đã được gán; chế độ Tự động; không lỗi đang khóa; không job khác; áp < 0.3 bar; cảm biến áp và đầu dò EC/pH bình thường; RS485 tới E8 sống; nhà màng và cặp thuốc hợp lệ, đang bật.
2. `OPEN_ZONE`: bật relay van nhà màng, chờ `t_valve` (3 s).
3. `PUMP_START`: bật R6. Trong `t_rise` (10 s) phải có DI1 và áp ≥ `P_min` (1.0 bar).
4. `PRE_WATER`: chạy nước sạch `pre_s`.
5. `DOSING`: bật relay cặp thuốc trên E8 trong `dose_s`; theo dõi áp, EC, pH.
6. `FLUSH`: tắt cặp thuốc, chạy nước sạch `flush_s`.
7. `PUMP_STOP`: tắt R6, chờ áp < 0.3 bar (tối đa 10 s).
8. `CLOSE_ZONE`: tắt van nhà màng, job `DONE`.

Lỗi ở bất kỳ bước nào → `FAULT`: tắt R6 ngay, tắt cặp thuốc, giữ van nhà màng mở `t_relief` (5 s) để xả áp rồi đóng, bật R7, phát `alarm_raised`, khóa.

Interlock (mỗi quy tắc có unit test riêng):

| Quy tắc | Chi tiết |
| --- | --- |
| 1 job mỗi cụm | Lệnh chạy khi đang có job → từ chối |
| 1 van nhà màng | Không bao giờ bật quá 1 relay trong B8 R1–R5 |
| 1 cặp thuốc | Không bao giờ bật quá 1 relay trong E8 R1–R5; chỉ bật ở `DOSING` |
| Bơm cần đường ra | Chỉ bật R6 khi đúng 1 van nhà màng đã mở đủ `t_valve` |
| Không đóng đường ra khi bơm chạy | Lệnh đóng van nhà màng khi R6 bật → từ chối |
| Quá áp | Áp > `P_trip` (4.0 bar) liên tục `t_trip` (400 ms) → `FAULT` |
| Thấp áp | Đang chạy mà áp < `P_min` quá `t_low` (5 s) → `FAULT` |
| Không lên áp | Hết `t_rise` mà chưa đạt `P_min` → `FAULT` |
| Contactor lệch | Lệnh R6 và DI1 lệch quá 1 s → `FAULT` |
| DI an toàn | DI2, DI3, DI5 tác động → `FAULT` ngay |
| Cảm biến áp hỏng | < 3.6 mA hoặc > 21 mA → không cho chạy; đang chạy thì `FAULT` |
| EC/pH ngoài ngưỡng | Ngoài [min, max] của công thức quá `t_ec` (15 s) khi `DOSING` → cảnh báo; nếu `stop_on_ec` thì chuyển `FLUSH` |
| EC không tăng | Vào `DOSING` sau `t_ec_rise` (30 s) mà EC tăng < 0.1 → cảnh báo "nghi bồn cạn hoặc tắc lọc" |
| Mất RS485 tới E8 | Đang `DOSING` → tắt cặp thuốc, cảnh báo, chuyển `FLUSH`; còn lại chạy bình thường |
| Trần thời gian | `pre_s + dose_s + flush_s + 120 s`; quá thì `FAULT` |

Lịch, đồng hồ, bộ đệm, mất điện:
- Lịch 48 giờ tới và config lưu ở "flash" (`./data/{id}/flash.json`). Thiết bị chạy theo đồng hồ của chính nó.
- Mất MQTT: job vẫn chạy theo tham số đã nhận. Telemetry và event ghi vào "thẻ SD" (`./data/{id}/buffer.jsonl`), gửi bù theo thứ tự khi có mạng, đánh dấu `replayed: true`.
- Mất điện (kịch bản hoặc kill process): khởi động lại thì mọi relay OFF, đọc lại flash, không chạy tiếp job dở; phát event `boot` với `reason: power_loss` và job đó thành `interrupted`.
- Watchdog: tick không chạy quá 2 s → tự khởi động lại logic, relay về OFF.

## 6. Cấp phép thiết bị (provisioning)

1. `simdevice` khởi động → `POST {api}/api/v1/devices/hello` với `{id, claim_key, model:"B8+E8v3-sim", fw_version, greenhouses}`. `claim_key` lấy từ cờ hoặc biến môi trường `FERTI_CLAIM_KEY` (mô phỏng khóa ghi lúc sản xuất).
2. Backend ghi thiết bị với trạng thái `pending` nếu chưa có, trả `{mqtt_url, mqtt_username:id, mqtt_password}`. Thiết bị lưu vào `./data/{id}/creds.json` để lần sau dùng lại.
3. Thiết bị kết nối EMQX, publish `status` (retained, có `claim_state:"pending"`) và telemetry bình thường. Khi chưa được gán thì từ chối `run_now` và `sync_schedule`.
4. UI quản lý hiện thiết bị trong mục **"Chờ gán"**. Admin gán vào trang trại, đặt tên cụm và tên nhà màng → backend gửi `set_config` (version 1) rồi `sync_schedule`.

## 7. Giao thức MQTT (hợp đồng — ghi đầy đủ vào `docs/mqtt-protocol.md`)

Tiền tố `ferti/{device_id}/`. JSON, thời gian RFC3339 có mili giây, đơn vị bar, mS/cm, °C. **Payload chỉ chứa thứ thiết bị thật đo được**; mức bồn và lưu lượng thuốc là "sự thật mô phỏng", chỉ hiện trong UI simulator.

| Topic | Chiều | QoS | Nội dung |
| --- | --- | --- | --- |
| `status` | thiết bị → server | 1, retained, LWT `{"online":false}` | online, fw_version, mode, state, claim_state, fault, config_version, schedule_version, buffer_len |
| `telemetry` | thiết bị → server | 0 | Số đo + IO. Gửi 2 s/lần khi chạy, 60 s/lần khi nghỉ; gửi ngay khi IO đổi hoặc số đo vượt deadband (áp 0.05, EC 0.05, pH 0.05), tối đa 5 bản tin/s |
| `event` | thiết bị → server | 1 | `job_step`, `job_done`, `alarm_raised`, `alarm_cleared`, `mode_changed`, `boot`, `buffer_replayed` |
| `cmd` | server → thiết bị | 1 | `sync_schedule`, `run_now`, `stop`, `reset_fault`, `set_config`, `ping` |
| `cmd/ack` | thiết bị → server | 1 | `{cmd_id, ok, reason?, device_ts}` |

Mọi bản tin từ thiết bị có `seq` tăng dần (lưu qua khởi động lại) và `ts` theo đồng hồ thiết bị.

Ví dụ telemetry:
```json
{"seq":10234,"ts":"2026-12-10T06:02:05.120+07:00","mode":"auto","state":"DOSING","job_id":"j-20261210-0600-c03-g2",
 "pressure_bar":2.47,"pressure2_bar":2.31,"ec":1.82,"ph":6.12,"water_temp_c":27.3,
 "b8_relays":"00000110","e8_relays":"00000010","di":"00001000","ai_ma":[0,0,7.95,7.70],"rs485":{"e8":true,"probe":true}}
```

Ví dụ `sync_schedule`:
```json
{"cmd_id":"c-8812","type":"sync_schedule","schedule_version":42,
 "jobs":[{"job_id":"j-20261210-0600-c03-g2","start_at":"2026-12-10T06:00:00+07:00","greenhouse":2,"dosing_pair":3,"pre_s":60,"dose_s":300,"flush_s":120}]}
```

Ví dụ `set_config`:
```json
{"cmd_id":"c-8813","type":"set_config","config_version":3,
 "greenhouses":[{"no":1,"name":"Nhà A1","enabled":true}],
 "dosing_pairs":[{"no":3,"name":"Công thức rau lá","enabled":true}],
 "floats":{"DI6":1,"DI7":2},
 "thresholds":{"p_trip_bar":4.0,"t_trip_ms":400,"p_min_bar":1.0,"t_rise_s":10,"t_low_s":5,"t_valve_s":3,"t_relief_s":5,"t_ec_s":15,"t_ec_rise_s":30},
 "telemetry":{"running_ms":2000,"idle_ms":60000}}
```

Quy tắc: thiết bị chỉ nhận config và lịch có version mới hơn bản đang giữ. Mọi lệnh đều phải có ack.

EMQX: bật HTTP authentication + authorization trỏ tới backend `POST /internal/emqx/auth` và `/internal/emqx/acl` (có header bí mật chung). Thiết bị chỉ publish/subscribe được `ferti/{chính nó}/#`. Backend dùng tài khoản superuser từ biến môi trường, subscribe bằng shared subscription `$share/backend/ferti/+/telemetry` (và tương tự cho `status`, `event`, `cmd/ack`).

## 8. Simulator `simdevice`

### 8.1 Dòng lệnh

```
./simdevice -id xxx-yyy-zzz [-api http://localhost:8080] [-broker tcp://localhost:1883]
            [-claim-key $FERTI_CLAIM_KEY] [-greenhouses 5] [-seed 42] [-port 7007] [-data ./data]
```

Mỗi lần chạy dựng lên **một cụm hoàn chỉnh** (bộ điều khiển + giàn châm + tối đa 5 nhà màng) với `id` đã cho.

### 8.2 Một UI chung ở cổng 7007

- Process đầu tiên bind được `127.0.0.1:7007` trở thành **hub**: phục vụ UI và nhận kết nối từ các process khác.
- Các process sau thấy cổng bận thì kết nối làm **peer** tới `ws://127.0.0.1:7007/peer?id=...`: gửi snapshot trạng thái 10 lần/s và log MQTT; nhận lệnh từ UI (chỉnh giá trị, tiêm lỗi, kịch bản).
- Hub cũng là một thiết bị như mọi process khác.
- Hub thoát: các peer tự kết nối lại (backoff 1–5 s) và thử bind 7007; process nào bind được thì thành hub mới. Trang UI tự kết nối lại.

### 8.3 UI 3D (three.js, ES module thuần, `OrbitControls` + `CSS2DRenderer`)

- Thanh bên: danh sách thiết bị (id, trạng thái MQTT, claim_state, state, lỗi). Bấm vào để xem cụm đó.
- Cảnh 3D low-poly, nhẹ, rõ ràng:
  - **Tủ điện:** B8, E8v3, đèn xanh, đèn đỏ, nút dừng khẩn, khóa Tự động/Tay, công tắc tay cho bơm và van.
  - **Giàn:** bơm (quay khi chạy); ống chính có lọc đĩa, cảm biến áp và đồng hồ áp cơ (kim chạy theo áp); đầu dò EC/pH; 2 venturi; 2 ống góp.
  - **10 đường thuốc:** bồn (mức dung dịch và màu theo bồn) → van tay → lọc → lưu lượng kế (phao cao theo lưu lượng) → van điện (sáng khi có điện) → ống góp.
  - **5 đường ra** có van nhà màng, nhãn "Nhà 1…5", khối nhà màng đơn giản ở cuối.
  - Nước chảy thể hiện bằng texture gạch đứt di chuyển dọc ống.
- **Annotation** (`CSS2DRenderer`, có đường dẫn tới điểm): mọi điểm đo và cơ cấu chấp hành (áp sau bơm, áp sau lọc, EC, pH, nhiệt độ, 10 lưu lượng kế, 10 bồn, 5 van nhà màng, 5 cặp van thuốc, bơm, contactor, công tắc áp cơ). Mỗi nhãn hiện giá trị + đơn vị + màu trạng thái.

### 8.4 Chỉnh giá trị và tiêm lỗi

Bấm vào annotation mở popover:
- Chế độ **Mô phỏng** (giá trị do `plant` tính) hoặc **Ghi đè** (slider/ô số đặt giá trị cố định).
- Lỗi riêng của điểm đó, ví dụ: cảm biến (đứt dây, chập, lệch +x), van (kẹt đóng, kẹt mở), bơm (yếu 50%, kẹt contactor, rơ-le nhiệt nhảy), bồn (cạn, đặt mức), lưu lượng kế (đặt L/phút), lọc (hệ số tắc 0–100%).

Bảng lỗi chung: mất mạng N giây, mất điện, mất RS485 tới E8, mất RS485 tới đầu dò, nhấn/nhả dừng khẩn, gạt Tự động/Tay.

### 8.5 Kịch bản dựng sẵn (một nút, có lời dẫn từng bước trong log)

1. Quá áp: van nhà màng đang mở bị kẹt đóng → áp tăng → bơm cắt.
2. Đứt dây cảm biến áp.
3. Bồn cạn giữa lúc châm → EC không tăng.
4. Lọc tắc dần → thấp áp.
5. Mất mạng 60 s giữa job → bộ đệm → gửi bù.
6. Mất điện giữa job → khởi động lại, job gián đoạn.
7. Contactor kẹt.
8. Rơ-le nhiệt nhảy.
9. Nhấn dừng khẩn.
10. EC vượt ngưỡng (bồn quá đặc).
11. Mất RS485 tới E8 khi đang châm.

Kịch bản chỉ thay đổi môi trường và lỗi; job được khởi chạy từ UI quản lý hoặc lịch. Hub có thêm nút **"Yêu cầu server chạy ngay"**: gọi REST của backend bằng token admin trong biến môi trường, để chứng minh vòng đầy đủ UI → server → MQTT → thiết bị.

### 8.6 Bằng chứng đồng bộ realtime

- Panel **Kết nối**: trạng thái MQTT, seq gửi gần nhất, số bản tin trong bộ đệm, thời điểm tx/rx gần nhất, RTT của `ping` gần nhất.
- Panel **Log MQTT**: 200 bản tin gần nhất (chiều, topic, seq, kích thước, bấm để xem JSON), lọc theo topic.
- Panel **So sánh với server**: mỗi giây gọi API backend lấy trạng thái server đang giữ cho thiết bị này, đặt cạnh "sự thật mô phỏng". Hiện độ trễ; xanh khi khớp trong deadband và trễ < 2 s.
- Sau khi mất mạng: hiện số bản tin bộ đệm giảm về 0 khi gửi bù xong.

### 8.7 API của hub (để viết script e2e)

`GET /api/devices`, `GET /api/devices/{id}/state`, `POST /api/devices/{id}/override {point, value|null}`, `POST /api/devices/{id}/fault {name, on, params}`, `POST /api/devices/{id}/scenario {name}`, `WS /ws` (stream cho UI).

## 9. Backend

### 9.1 Module (một binary, chia package rõ để tách service sau)

- `ingest`: nhận MQTT, ghi telemetry/event/ack, cập nhật trạng thái realtime trong bộ nhớ, đẩy WebSocket.
- `provision`: `/devices/hello`, cấp mật khẩu MQTT (lưu hash), gán thiết bị.
- `scheduler`: sinh job, giới hạn bơm, đồng bộ lịch, phát hiện job bị lỡ.
- `alert`: lưu cảnh báo, luật phía server, interface `Notifier` (giai đoạn 1 chỉ có bản trong UI; stub Telegram/Zalo/SMS).
- `api`: REST + WebSocket, đăng nhập admin (biến môi trường `ADMIN_USER`, `ADMIN_PASS`), cookie phiên.
- `emqxhook`: auth + ACL.

### 9.2 Bảng dữ liệu (`goose` migrations, truy vấn bằng `sqlc`)

- `farms(id, name, address, max_concurrent_pumps default 2)`
- `devices(id pk text, claim_state, model, fw_version, mqtt_password_hash, first_seen, last_seen, online)`
- `clusters(id, farm_id, device_id unique, name, config_version, config jsonb, schedule_version)`
- `greenhouses(id, cluster_id, no 1–5, name, enabled)`
- `recipes(id, farm_id, name, dosing_pair 1–5, pre_s, dose_s, flush_s, ec_min, ec_max, ph_min, ph_max, stop_on_ec)`
- `schedules(id, cluster_id, greenhouse_id, recipe_id, start_time, days_of_week, valid_from, valid_to, enabled)`
- `jobs(id pk text, schedule_id null, cluster_id, greenhouse_id, recipe_id, start_at, planned_start_at, state, step, started_at, ended_at, fault_code, source manual|schedule)`. Trạng thái: `planned → synced → running → done | failed | missed | interrupted | cancelled`.
- `telemetry` (hypertable): `ts, received_at, device_id, seq, pressure_bar, pressure2_bar, ec, ph, water_temp_c, b8_relays, e8_relays, di, state, job_id, replayed`. Unique `(device_id, seq)` để gửi bù không bị trùng.
- `events(ts, received_at, device_id, seq, type, payload jsonb)`
- `alarms(id, cluster_id, job_id, code, severity, raised_at, cleared_at, acked_at, ack_note)`
- `commands(cmd_id, device_id, type, payload, sent_at, ack_at, ok, reason, rtt_ms)`

Chính sách lưu: telemetry gốc 90 ngày; continuous aggregate theo phút giữ 2 năm.

### 9.3 REST (tiền tố `/api/v1`)

`POST /auth/login`, `POST /auth/logout`, `GET /me`
`POST /devices/hello`, `GET /devices?claim_state=pending`, `POST /devices/{id}/assign {farm_id, cluster_name, greenhouse_names[]}`
`GET|POST|PATCH /farms`
`GET /farms/{id}/overview` (cụm + nhà màng + trạng thái live + cảnh báo mở)
`GET /clusters/{id}`, `PATCH /clusters/{id}/config`, `POST /clusters/{id}/run-now {greenhouse_no, recipe_id}`, `POST /clusters/{id}/stop`, `POST /clusters/{id}/reset-fault`, `POST /clusters/{id}/ping`
`GET /clusters/{id}/telemetry?from&to&bucket`, `GET /clusters/{id}/commands`
`CRUD /recipes`, `CRUD /schedules`, `GET /schedules/preview?farm_id&from&to` (job sẽ sinh ra, kèm cảnh báo lệch giờ)
`GET /jobs?cluster_id&from&to&state`, `GET /jobs/{id}` (các bước + telemetry trong job)
`GET /alarms?state=open|closed&severity`, `POST /alarms/{id}/ack {note}`
`GET /devices/{id}/server-state` (cho panel so sánh của simulator)

### 9.4 WebSocket `/api/v1/ws`

Đẩy: `cluster_state`, `telemetry`, `job_update`, `alarm`, `device_pending`, `cmd_ack`. Client đăng ký theo `farm_id` hoặc `cluster_id`. Mỗi bản tin có `device_ts`, `received_at`, `pushed_at` để UI tính độ trễ đầu-cuối.

### 9.5 Scheduler

- Chạy mỗi phút và ngay khi lịch, công thức hoặc config đổi: sinh job cho 48 giờ tới.
- Giới hạn `max_concurrent_pumps` theo trang trại: job vượt giới hạn bị dời sang sau khi job trước dự kiến kết thúc; lưu `planned_start_at` gốc; UI hiện cảnh báo dời giờ.
- Mỗi cụm có tập job thay đổi → tăng `schedule_version`, gửi `sync_schedule`, chờ ack; job thành `synced`.
- Quá giờ 5 phút chưa có event bắt đầu → `missed` + cảnh báo.
- Event từ thiết bị cập nhật trạng thái job.

### 9.6 Cảnh báo

Nguồn:
- **Thiết bị** (qua event): quá áp, công tắc áp cơ, dừng khẩn, rơ-le nhiệt, không lên áp, thấp áp, contactor lệch, cảm biến hỏng, EC/pH ngoài ngưỡng, EC không tăng, bồn cạn, mất RS485, job gián đoạn.
- **Server:** cụm offline > 5 phút, job bị lỡ, lệnh không có ack sau 30 s.

Mức: Khẩn, Cao, Trung bình, Thấp. Giai đoạn 1: lưu, đẩy WebSocket, UI hiện toast + âm báo cho Khẩn/Cao, nhắc lại mỗi 5 phút đến khi xác nhận. Lỗi đang khóa chỉ hết khi `reset_fault` thành công.

## 10. UI quản lý (React, tiếng Việt, dùng tốt trên điện thoại)

1. **Đăng nhập.**
2. **Tổng quan trang trại:** chọn trang trại; lưới thẻ cụm (online, chế độ, bước hiện tại, nhà màng đang châm, sparkline áp/EC/pH 15 phút, số cảnh báo mở, độ trễ dữ liệu); mục "Chờ gán" với hộp thoại gán thiết bị; tạo/sửa trang trại (tên, `max_concurrent_pumps`).
3. **Chi tiết cụm:**
   - Sơ đồ 2D (SVG) giàn châm: bơm, 5 van nhà màng, 5 cặp thuốc, cảm biến, tô màu theo trạng thái thật.
   - Số đo realtime + biểu đồ 15 phút.
   - Nút: Chạy ngay (chọn nhà màng + công thức), Dừng, Reset lỗi (xác nhận), Ping (hiện RTT).
   - Sửa ngưỡng và tên; nhật ký lệnh (lệnh, ack, RTT, lý do từ chối).
4. **Lịch:** lịch tuần theo cụm và nhà màng; tạo lịch lặp (giờ, ngày trong tuần, nhà màng, công thức, hiệu lực); xem trước job 48 giờ với huy hiệu "đã đồng bộ"; cảnh báo trùng giờ và dời giờ do giới hạn bơm.
5. **Công thức:** CRUD (cặp thuốc, `pre_s`, `dose_s`, `flush_s`, ngưỡng EC/pH, dừng khi lệch).
6. **Lịch sử job:** bảng lọc theo cụm, nhà màng, trạng thái, khoảng ngày; chi tiết job = dòng thời gian các bước + biểu đồ áp/EC/pH trong job (đánh dấu đoạn dữ liệu gửi bù).
7. **Cảnh báo:** đang mở / đã đóng, lọc theo mức, xác nhận kèm ghi chú, nút reset lỗi cho cụm.

Trạng thái live lấy từ WebSocket (Zustand); dữ liệu lịch sử lấy qua TanStack Query.

## 11. Môi trường dev

- `docker-compose.yml`: `emqx` (bật HTTP auth/authz trỏ tới backend), `timescaledb`, `server`, `web` (Vite dev). Có healthcheck.
- `.env.example`: `ADMIN_USER`, `ADMIN_PASS`, `FERTI_CLAIM_KEY`, `EMQX_HOOK_SECRET`, `MQTT_SUPERUSER`, `MQTT_SUPERPASS`, `DATABASE_URL`.
- `Makefile`: `up`, `down`, `migrate`, `server`, `web`, `build-sim`, `sim ID=...`, `sims N=3` (chạy `sim-001`…`sim-00N`), `test`, `e2e`.
- `make seed`: 1 trang trại mẫu, 3 công thức mẫu.
- README: từ máy trống tới demo trong 5 lệnh.

## 12. Milestone

1. **M1 – Nền:** repo, compose, migration, `pkg/protocol`, `docs/mqtt-protocol.md`.
2. **M2 – Lõi thiết bị:** `plant` + `fw` + `hal` chạy headless, test bảng cho mọi interlock và mọi bước state machine.
3. **M3 – Backend + MQTT:** provisioning, EMQX hook, ingest, REST cơ bản, WebSocket; simdevice kết nối và gửi dữ liệu thật.
4. **M4 – Hub simulator + UI 3D:** hub/peer, cảnh 3D, annotation, chỉnh giá trị, lỗi, kịch bản, panel đồng bộ.
5. **M5 – Scheduler + lệnh:** lịch, giới hạn bơm, `sync_schedule`, `run_now`/`stop`/`reset_fault`/`ping`, job bị lỡ.
6. **M6 – UI quản lý:** 7 màn hình ở mục 10.
7. **M7 – Cảnh báo + e2e:** luật cảnh báo, toast/âm báo, `scripts/e2e.sh` chạy toàn bộ tiêu chí ở mục 13.

## 13. Tiêu chí nghiệm thu

1. `make up && make sims N=3` → 3 thiết bị hiện trong "Chờ gán" trên UI quản lý trong 5 s.
2. Gán 3 thiết bị vào 1 trang trại → `set_config` có ack trong 2 s; UI 3D hiện tên nhà màng mới.
3. Kéo slider áp trong simulator → biểu đồ trên UI quản lý cập nhật trong 1 s; panel so sánh báo xanh.
4. Bấm "Chạy ngay" trên UI quản lý → mô hình 3D chạy đúng thứ tự: mở van nhà màng, bơm quay, áp lên, cặp thuốc mở, phao lưu lượng kế nhô lên, EC tăng, súc, tắt bơm, đóng van. Job `done` trong lịch sử, có biểu đồ.
5. 3 cụm cùng lịch 06:00, giới hạn 2 bơm → cụm thứ ba bị dời giờ và UI báo rõ.
6. Kịch bản quá áp → bơm tắt trong ≤ 1 s, cảnh báo Khẩn trên UI quản lý ≤ 2 s, cụm khóa đến khi reset.
7. Mất mạng 60 s giữa job → job vẫn chạy xong; có mạng lại thì dữ liệu gửi bù, biểu đồ không có lỗ, không trùng `seq`.
8. Mất điện giữa job → job `interrupted`, không tự chạy lại; relay đều OFF sau khởi động.
9. Gửi `run_now` khi cụm đang chạy → ack `ok:false` kèm lý do; lệnh đóng van nhà màng khi bơm chạy bị từ chối.
10. Tắt process hub → process khác lên làm hub, UI 7007 tự kết nối lại trong 5 s.
11. `go test ./...` xanh; mọi interlock ở mục 5.3 có test.

## 14. Ghi chú

- Các tham số vật lý và ngưỡng là giả định mô phỏng; giữ chúng trong config, không hard-code.
- Gói `fw` là bản thiết kế của firmware thật: tránh goroutine trong logic, mọi thời gian đi qua clock inject, mọi IO đi qua `hal`.
- Không đưa vào MQTT những gì thiết bị thật không đo được.
- Thiết kế UI và code sao cho thêm Telegram/Zalo/SMS và nhiều người dùng ở giai đoạn 2 không phải sửa lõi.
