extends Node
## 虚拟下位机桩：无硬件时按协议帧模拟投币与按键，供联调。

signal frame_emitted(command: int, payload: PackedByteArray)

const CMD_COIN := 0x01
const CMD_BUTTON := 0x02

func emit_coin() -> void:
	_emit(CMD_COIN, PackedByteArray([0x01]))

func emit_button() -> void:
	_emit(CMD_BUTTON, PackedByteArray([0x01]))

func _emit(command: int, payload: PackedByteArray) -> void:
	frame_emitted.emit(command, payload)
