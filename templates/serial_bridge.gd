extends Node
## 串口初始化骨架：机台运行必须打通本地串口（Android 桥接插件），打不开就是未连接，不自动降级冒充有硬件。
## 虚拟下位机只在开发期无硬件联调时使用（非 Android 或未装配桥接插件），调用方显式 simulate_* 触发。
## 串口参数读取本地 scripts/serial_config.json（部署真值权威在本地配置，规格书 hardware.serial 只是初始值），禁止硬编码端口与波特率。

signal frame_received(command: int, payload: PackedByteArray)
signal bytes_received(payload: PackedByteArray)
signal connection_changed(connected: bool)

const BRIDGE_SINGLETON := "GameArenaBridge"
const CONFIG_PATH := "res://scripts/serial_config.json"
const DEFAULT_SERIAL := {
	"port": "ttyS0",
	"baud_rate": 115200,
	"data_bits": 8,
	"stop_bits": 1,
	"parity": "none",
}

var _serial_config: Dictionary = DEFAULT_SERIAL
var _virtual_mcu: Node = null
var _bridge: Object = null
var _connected := false

func _ready() -> void:
	_serial_config = _load_serial_config()
	_connected = _try_open_serial()
	connection_changed.emit(_connected)
	if not _connected:
		if _is_dev_runtime():
			# 开发期（编辑器/桌面）无硬件：挂虚拟下位机供 simulate_coin/simulate_button 联调。
			_start_virtual_mcu()
		else:
			# 真机运行环境：串口初始化失败就是故障，不降级虚拟下位机，
			# 由上层按“串口未连接”状态显式处理并落盘日志，不静默冒充有硬件。
			push_error("串口初始化失败：请检查 native 桥接插件、串口端口与波特率配置")

## 串口参数读取本地 scripts/serial_config.json（部署真值权威在本地配置，规格书 hardware.serial 只是初始值），
## 缺失或非法时退回默认值，不硬编码在代码里。
func _load_serial_config() -> Dictionary:
	if not FileAccess.file_exists(CONFIG_PATH):
		return DEFAULT_SERIAL
	var file := FileAccess.open(CONFIG_PATH, FileAccess.READ)
	if file == null:
		return DEFAULT_SERIAL
	var parsed = JSON.parse_string(file.get_as_text())
	if typeof(parsed) != TYPE_DICTIONARY:
		return DEFAULT_SERIAL
	var merged := DEFAULT_SERIAL.duplicate()
	for key in merged.keys():
		if not parsed.has(key) or parsed[key] == null:
			continue
		# 平台未填的数值字段会落成 0，必须视为缺失，否则 0 波特率会覆盖默认值。
		if typeof(merged[key]) == TYPE_INT:
			if int(parsed[key]) > 0:
				merged[key] = int(parsed[key])
			continue
		var text := str(parsed[key])
		if text != "":
			merged[key] = text
	return merged

## 串口是否已连接。
## 不能命名为 is_connected：Object 已内置 is_connected(signal, callable)，同名不同签名会导致解析失败。
func is_serial_connected() -> bool:
	return _connected

## 是否为开发期无硬件运行时（编辑器或桌面调试）。真机（Android 等）恒为 false。
func _is_dev_runtime() -> bool:
	if OS.has_feature("editor"):
		return true
	var os_name := OS.get_name()
	return os_name == "Windows" or os_name == "macOS" or os_name == "Linux"

## 无硬件联调：模拟投币，仅在虚拟下位机生效；真实串口下由 MCU 上报。
func simulate_coin() -> void:
	if _virtual_mcu != null:
		_virtual_mcu.emit_coin()

## 无硬件联调：模拟按键，仅在虚拟下位机生效。
func simulate_button() -> void:
	if _virtual_mcu != null:
		_virtual_mcu.emit_button()

## 发送一帧到 MCU。未连接时返回 false，由调用方决定是否忽略。
func send_frame(command: int, payload: PackedByteArray) -> bool:
	if not _connected or _bridge == null:
		return false
	var frame := PackedByteArray([command])
	frame.append_array(payload)
	return bool(_bridge.call("writeSerial", frame))

func _try_open_serial() -> bool:
	# 非 Android 平台或插件未装配时直接降级，不抛异常。
	if not Engine.has_singleton(BRIDGE_SINGLETON):
		return false
	_bridge = Engine.get_singleton(BRIDGE_SINGLETON)
	var opened := bool(_bridge.call(
		"initializeSerial",
		String(_serial_config.get("port", DEFAULT_SERIAL.port)),
		int(_serial_config.get("baud_rate", DEFAULT_SERIAL.baud_rate)),
		int(_serial_config.get("data_bits", DEFAULT_SERIAL.data_bits)),
		int(_serial_config.get("stop_bits", DEFAULT_SERIAL.stop_bits)),
		String(_serial_config.get("parity", DEFAULT_SERIAL.parity))
	))
	if not opened:
		_bridge = null
		return opened
	# 真实串口上行由桥接层通过 serial_uplink 信号交付原始字节。
	_bridge.connect("serial_uplink", _on_serial_uplink)
	return opened

func _on_serial_uplink(payload: PackedByteArray) -> void:
	bytes_received.emit(payload)

func _start_virtual_mcu() -> void:
	_virtual_mcu = preload("res://scripts/virtual_mcu.gd").new()
	add_child(_virtual_mcu)
	_virtual_mcu.frame_emitted.connect(_on_frame_emitted)

func _on_frame_emitted(command: int, payload: PackedByteArray) -> void:
	frame_received.emit(command, payload)

func _exit_tree() -> void:
	if _bridge != null:
		if _bridge.is_connected("serial_uplink", _on_serial_uplink):
			_bridge.disconnect("serial_uplink", _on_serial_uplink)
		_bridge.call("closeSerial")
		_bridge = null
	_connected = false
