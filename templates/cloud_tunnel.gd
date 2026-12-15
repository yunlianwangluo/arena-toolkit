extends Node
## 云端下行订阅骨架：平台桥接层把云端指令直接中继到 MCU，游戏侧只订阅旁路信号。
## 未装配桥接插件时保持静默，不影响游戏主流程。

signal bypass_received(payload: PackedByteArray)

const BRIDGE_SINGLETON := "GameArenaBridge"
const CONFIG_PATH := "res://scripts/cloud_tunnel_config.json"

var _bridge: Object = null

func _ready() -> void:
	if not Engine.has_singleton(BRIDGE_SINGLETON):
		return
	_bridge = Engine.get_singleton(BRIDGE_SINGLETON)
	# 云端通道与本地串口完全独立：这里自行初始化云通道上下文，
	# 不依赖串口初始化是否执行/成功（不开串口也能连云端）。
	_bridge.call("initializeCloudTunnel")
	_configure_tunnel()
	_bridge.connect("bypass_signal", _on_bypass_signal)
	_bridge.call("subscribeBypassSignal")

## 下行通道参数由平台首次启动下发（Q10），APK 内不内置凭据。
## 配置缺失时保持未连接，游戏照常运行。
func _configure_tunnel() -> void:
	if not FileAccess.file_exists(CONFIG_PATH):
		return
	var file := FileAccess.open(CONFIG_PATH, FileAccess.READ)
	if file == null:
		return
	var parsed = JSON.parse_string(file.get_as_text())
	if typeof(parsed) != TYPE_DICTIONARY:
		return
	_bridge.call(
		"configureCloudTunnel",
		String(parsed.get("host", "")),
		int(parsed.get("port", 0)),
		String(parsed.get("chip_id", "")),
		String(parsed.get("firmware_version", "")),
		int(parsed.get("device_type", 0))
	)

func is_configured() -> bool:
	if _bridge == null:
		return false
	return bool(_bridge.call("isCloudTunnelConfigured"))

func _on_bypass_signal(payload: PackedByteArray) -> void:
	bypass_received.emit(payload)

func _exit_tree() -> void:
	if _bridge == null:
		return
	_bridge.call("unsubscribeBypassSignal")
	if _bridge.is_connected("bypass_signal", _on_bypass_signal):
		_bridge.disconnect("bypass_signal", _on_bypass_signal)
	_bridge = null
