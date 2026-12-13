extends CanvasLayer
class_name CutscenePlayer
## 过场视频播放骨架（平台注入，只调用不改）：把 assets/<role>/ 下的视频交给
## VideoStreamPlayer 播放，播完或调用 skip() 时发出 finished，由场景切换逻辑接管。
## 用法：add_child(CutscenePlayer.new()) 后调用 play("res://assets/cutscene/intro.mp4")。

signal finished

var _player: VideoStreamPlayer
var _playing := false

func _ready() -> void:
	_player = VideoStreamPlayer.new()
	_player.visible = false
	_player.finished.connect(_on_finished)
	add_child(_player)

## 播放指定视频；文件缺失或加载失败时直接发出 finished，避免卡死主流程。
func play(path: String) -> void:
	if not ResourceLoader.exists(path):
		push_warning("过场视频不存在: %s" % path)
		finished.emit()
		return
	var stream := load(path) as VideoStream
	if stream == null:
		push_warning("过场视频无法加载: %s" % path)
		finished.emit()
		return
	_player.stream = stream
	_player.visible = true
	_player.play()
	_playing = true

## 跳过当前过场，立即结束。
func skip() -> void:
	if not _playing:
		return
	_player.stop()
	_finish()

func _on_finished() -> void:
	_finish()

func _finish() -> void:
	if not _playing:
		return
	_playing = false
	_player.visible = false
	finished.emit()
