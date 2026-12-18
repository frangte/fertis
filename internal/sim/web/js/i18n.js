// Tiny i18n: t('key', {var}) → string. Vietnamese is the default and only full dict.
const dicts = {
  vi: {
    title: 'Mô phỏng giàn châm',
    devices: 'Thiết bị', noDevices: 'Chưa có thiết bị', hub: 'HUB',
    wsConnecting: 'Đang kết nối hub…', wsConnected: 'Đã kết nối hub', wsLost: 'Mất kết nối hub, đang thử lại…',
    mock: 'Chế độ giả lập (mock)',
    // MQTT / conn
    'mqtt.provisioning': 'Đang cấp phép', 'mqtt.connecting': 'Đang kết nối', 'mqtt.connected': 'Đã kết nối',
    'mqtt.down': 'Mất kết nối', 'mqtt.net_fault': 'Mất mạng (lỗi tiêm)', 'mqtt.power_off': 'Mất điện',
    'claim.pending': 'Chờ gán', 'claim.assigned': 'Đã gán', 'claim.': '—',
    'mode.auto': 'Tự động', 'mode.manual': 'Tay', 'mode.': '—',
    // states
    'state.IDLE': 'Nghỉ', 'state.PRECHECK': 'Kiểm tra', 'state.OPEN_ZONE': 'Mở van nhà',
    'state.PUMP_START': 'Khởi động bơm', 'state.PRE_WATER': 'Nước trước', 'state.DOSING': 'Châm phân',
    'state.FLUSH': 'Súc rửa', 'state.PUMP_STOP': 'Tắt bơm', 'state.CLOSE_ZONE': 'Đóng van nhà', 'state.FAULT': 'LỖI',
    'state.': '—',
    // panels
    conn: 'Kết nối', mqttState: 'MQTT', broker: 'Broker', claimState: 'Trạng thái gán', lastSeq: 'Seq gửi gần nhất',
    bufferLen: 'Bản tin trong bộ đệm', lastTx: 'Gửi gần nhất', lastRx: 'Nhận gần nhất', pingRtt: 'RTT ping',
    netDownUntil: 'Mất mạng đến', ago: '{s} giây trước', never: 'chưa có',
    compare: 'So sánh với server', field: 'Trường', device: 'Thiết bị', server: 'Server', lag: 'Độ trễ',
    compareOk: 'KHỚP', compareBad: 'LỆCH', compareNone: 'Chưa có dữ liệu so sánh', checkedAt: 'Kiểm tra lúc',
    mqttLog: 'Log MQTT', allTopics: 'Tất cả topic', dir: 'Chiều', topic: 'Topic', size: 'Kích thước', time: 'Thời gian',
    clickToView: 'Bấm một dòng để xem JSON', close: 'Đóng',
    globalFaults: 'Lỗi chung', netDown: 'Mất mạng', seconds: 'giây', powerLoss: 'Mất điện', rs485E8: 'Mất RS485 tới E8',
    rs485Probe: 'Mất RS485 tới đầu dò', estop: 'Dừng khẩn', press: 'Nhấn', release: 'Nhả', modeSwitch: 'Khóa Tự động/Tay',
    toAuto: 'Gạt về Tự động', toManual: 'Gạt về Tay', fwHang: 'Treo firmware (watchdog)', on: 'Bật', off: 'Tắt',
    apply: 'Áp dụng', active: 'đang bật', resetBtn: 'Reset tại tủ',
    scenarios: 'Kịch bản dựng sẵn', clearAll: 'Xóa mọi lỗi / ghi đè', narration: 'Lời dẫn', step: 'Bước',
    'sc.overpressure': '1. Quá áp (van nhà kẹt đóng)', 'sc.pressure_open_wire': '2. Đứt dây cảm biến áp',
    'sc.tank_empty': '3. Bồn cạn khi châm', 'sc.filter_clog': '4. Lọc tắc dần', 'sc.net_loss': '5. Mất mạng 60 s',
    'sc.power_loss': '6. Mất điện giữa job', 'sc.contactor_stuck': '7. Contactor kẹt', 'sc.thermal_trip': '8. Rơ-le nhiệt nhảy',
    'sc.estop': '9. Nhấn dừng khẩn', 'sc.ec_high': '10. EC vượt ngưỡng', 'sc.rs485_e8_lost': '11. Mất RS485 tới E8',
    runNowServer: 'Yêu cầu server chạy ngay', greenhouse: 'Nhà màng', recipeId: 'Mã công thức (trống = đầu tiên)', send: 'Gửi',
    job: 'Job', noJob: 'Không có job', pair: 'Cặp thuốc', water: 'Nước trắng', elapsed: 'Đã chạy', fault: 'Lỗi', warnings: 'Cảnh báo',
    labelsCompact: 'Ẩn nhãn bồn & lưu lượng kế',
    // popover
    simulate: 'Mô phỏng', override: 'Ghi đè', faults: 'Lỗi', value: 'Giá trị', noFaults: 'Không có lỗi riêng',
    ok: 'Thành công', failed: 'Thất bại', sent: 'Đã gửi',
    // points
    'pt.pressure': 'Áp sau bơm', 'pt.pressure2': 'Áp sau lọc', 'pt.ec': 'EC', 'pt.ph': 'pH', 'pt.water_temp': 'Nhiệt độ nước',
    'pt.flowmeter': 'Lưu lượng kế {n}', 'pt.tank': 'Bồn {n}', 'pt.zone': 'Van nhà {n}', 'pt.pair': 'Cặp thuốc {n}',
    'pt.pump': 'Bơm', 'pt.contactor': 'Contactor', 'pt.pswitch': 'Công tắc áp cơ', 'pt.filter': 'Lọc đĩa',
    greenhouseN: 'Nhà {n}', open: 'Mở', closed: 'Đóng', running: 'Chạy', stopped: 'Dừng', tripped: 'Đã cắt', normal: 'Bình thường',
    air: 'hút khí', low: 'cạn', coil: 'cuộn', contacts: 'tiếp điểm', aux: 'DI1',
    // faults
    'f.open_wire': 'Đứt dây (0 mA)', 'f.short': 'Chập (22 mA)', 'f.offset': 'Lệch +x', 'f.stuck_closed': 'Kẹt đóng',
    'f.stuck_open': 'Kẹt mở', 'f.weak': 'Bơm yếu 50%', 'f.contactor_stuck_closed': 'Contactor kẹt đóng (dính)',
    'f.contactor_stuck_open': 'Contactor kẹt mở', 'f.thermal_trip': 'Rơ-le nhiệt nhảy', 'f.empty': 'Bồn cạn',
    'f.clog': 'Hệ số tắc (%)',
    // cabinet
    cabinet: 'Tủ điện', handPump: 'Công tắc tay bơm (Tự động: yêu cầu relay qua firmware)', handZone: 'Công tắc tay van nhà {n}', handPair: 'Công tắc tay cặp {n}',
    handOnlyManual: 'Ở chế độ Tự động, công tắc gửi yêu cầu relay qua khóa liên động firmware',
  },
};
let lang = 'vi';
export function t(key, vars) {
  let s = dicts[lang][key] ?? key;
  if (vars) for (const [k, v] of Object.entries(vars)) s = s.replaceAll(`{${k}}`, v);
  return s;
}
// Fill [data-i18n] elements once at startup.
export function applyI18n(root = document) {
  root.querySelectorAll('[data-i18n]').forEach((el) => { el.textContent = t(el.dataset.i18n); });
  document.title = t('title');
}
