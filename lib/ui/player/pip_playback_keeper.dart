import 'dart:async';
import 'dart:io';

import 'package:flutter/material.dart';
import 'package:media_kit/media_kit.dart';
import 'package:media_kit_video/src/video_controller/ohos_video_controller/real.dart';

import '../../local_store.dart';
import '../../picture_in_picture.dart';
import '../app_navigator.dart';
import 'playback_handle.dart';
import 'playback_page.dart';

/// ohos: 记录 mpv 当前输出的 surface，负责 wid 在应用内 surface 与
/// 画中画 surface 之间切换与恢复（含 [PiPDebug] 诊断日志）。
class OhosPipSurface {
  OhosPipSurface(this._handle);

  final PlaybackHandle _handle;
  String? _lastSurface;
  int _lastWidth = 0;
  int _lastHeight = 0;
  Player? _player;

  Future<OhosVideoController?> _controllerFor(Player player) async {
    final controller = _handle.video(player);
    if (controller == null) {
      // ignore: avoid_print
      print('[PiPDebug] no video controller');
      return null;
    }
    final Object ready;
    try {
      ready = await controller.platform.future;
    } catch (error) {
      // ignore: avoid_print
      print('[PiPDebug] platform future error: $error');
      return null;
    }
    if (ready is! OhosVideoController) {
      // ignore: avoid_print
      print('[PiPDebug] not ohos controller: $ready');
      return null;
    }
    return ready;
  }

  /// surfaceId 非空表示切到画中画 surface；null 表示恢复应用内 surface。
  Future<void> apply(String? surfaceId, int width, int height) async {
    if (!Platform.isOhos) return;
    // ignore: avoid_print
    print('[PiPDebug] apply sid=$surfaceId w=$width h=$height');
    if (surfaceId != null && surfaceId.isNotEmpty) {
      if (!PictureInPicture.instance.active) {
        // 小窗已关闭的陈旧尺寸事件，忽略。
        // ignore: avoid_print
        print('[PiPDebug] pip inactive, drop stale surface event');
        return;
      }
      if (width <= 0 || height <= 0) {
        // XComponent 尚未布局完成：此刻切 wid 会让 mpv 在未定尺寸的
        // buffer queue 上建 EGL 导致黑屏，等首个有效尺寸再切。
        // ignore: avoid_print
        print('[PiPDebug] surface unsized, defer wid switch');
        return;
      }
    }
    final ready = await _controllerFor(_handle.session.player);
    if (ready == null) return;
    try {
      if (surfaceId != null && surfaceId.isNotEmpty) {
        await ready.setProperty('ohos-surface-size', '${width}x$height');
        _lastWidth = width;
        _lastHeight = height;
        if (surfaceId != _lastSurface) {
          await ready.setProperty('wid', surfaceId);
          _lastSurface = surfaceId;
          _player = _handle.session.player;
          await _logMpvState(ready, 'switched');
        } else {
          // ignore: avoid_print
          print('[PiPDebug] same surface, size-only update');
        }
        return;
      }
      if (_lastSurface == null) {
        // ignore: avoid_print
        print('[PiPDebug] already on flutter surface, skip restore');
        return;
      }
      final rect = ready.rect.value;
      if (rect != null && rect.width > 0 && rect.height > 0) {
        await ready.setProperty(
          'ohos-surface-size',
          '${rect.width.toInt()}x${rect.height.toInt()}',
        );
      }
      final wid = ready.wid.value;
      if (wid != null) {
        await ready.setProperty('wid', wid.toString());
      }
      _lastSurface = null;
      _lastWidth = 0;
      _lastHeight = 0;
      _player = _handle.session.player;
      await _logMpvState(ready, 'restored');
    } catch (error) {
      // ignore: avoid_print
      print('[PiPDebug] setProperty error: $error');
    }
  }

  /// 会话切换底层播放器（自动切集换 standby、引擎回退）后调用：
  /// 若正处于画中画 surface，把 wid 迁移到新播放器，并把旧播放器的
  /// wid 还原回其纹理，避免新旧播放器争抢小窗导致黑屏。
  void sync() {
    final player = _handle.session.player;
    final previous = _player;
    if (identical(player, previous)) return;
    _player = player;
    final surface = _lastSurface;
    if (surface == null) return;
    if (!PictureInPicture.instance.active) return;
    unawaited(_reattach(previous, player, surface));
  }

  Future<void> _reattach(
    Player? previous,
    Player player,
    String surface,
  ) async {
    // ignore: avoid_print
    print('[PiPDebug] reattach sid=$surface player changed');
    if (previous != null && !identical(previous, player)) {
      final old = await _controllerFor(previous);
      if (old != null) {
        try {
          final wid = old.wid.value;
          if (wid != null) {
            await old.setProperty('wid', wid.toString());
          }
        } catch (error) {
          // ignore: avoid_print
          print('[PiPDebug] restore old player wid error: $error');
        }
      }
    }
    final ready = await _controllerFor(player);
    if (ready == null) return;
    try {
      if (_lastWidth > 0 && _lastHeight > 0) {
        await ready.setProperty('ohos-surface-size', '${_lastWidth}x$_lastHeight');
      }
      await ready.setProperty('wid', surface);
      await _logMpvState(ready, 'reattached');
    } catch (error) {
      // ignore: avoid_print
      print('[PiPDebug] reattach error: $error');
    }
  }

  Future<void> _logMpvState(
    OhosVideoController controller,
    String phase,
  ) async {
    try {
      final player = controller.platform;
      final wid = await player.getProperty('wid');
      final voConfigured = await player.getProperty('vo-configured');
      final videoFormat = await player.getProperty('video-format');
      // ignore: avoid_print
      print(
        '[PiPDebug] $phase wid=$wid vo-configured=$voConfigured video-format=$videoFormat',
      );
    } catch (error) {
      // ignore: avoid_print
      print('[PiPDebug] $phase state probe error: $error');
    }
  }
}

/// ohos「应用内小窗播放」：用户退出播放页后接管播放 handle，
/// 让画中画小窗继续播放；点小窗「恢复」时把 handle 交回新推入的播放页。
class PipPlaybackKeeper {
  PipPlaybackKeeper._();

  static final instance = PipPlaybackKeeper._();
  static final _pip = PictureInPicture.instance;

  PlaybackHandle? _handle;
  LocalStore? _store;
  OhosPipSurface? _surface;
  StreamSubscription<bool>? _playing;
  Player? _bound;

  bool get holding => _handle != null;

  /// 播放页 dispose 时调用。返回 true 表示 keeper 已接管 handle，
  /// 调用方须跳过 `PictureInPicture.clear()` 与 `handle.dispose()`。
  bool maybeKeep(
    PlaybackHandle handle,
    LocalStore store,
    OhosPipSurface surface,
  ) {
    if (!Platform.isOhos || !_pip.active) return false;
    if (!store.playbackPreferences.inAppPictureInPicture) return false;
    _release();
    _handle = handle;
    _store = store;
    _surface = surface;
    handle.session.addListener(_sync);
    _pip.onAction = _action;
    _pip.onSurfaceChanged = _surface!.apply;
    _pip.onDeactivated = _deactivated;
    _sync();
    return true;
  }

  /// 播放页 initState 时调用：若 keeper 持有的是同一个 handle（小窗恢复），
  /// 页面直接接管；若打开了别的播放，则释放 keeper 持有的旧会话并关闭小窗。
  void adopt(PlaybackHandle handle) {
    final held = _handle;
    if (held == null) return;
    _teardown();
    if (identical(held, handle)) return;
    _pip.clear();
    held.dispose();
  }

  void _teardown() {
    _handle?.session.removeListener(_sync);
    unawaited(_playing?.cancel());
    _playing = null;
    _bound = null;
    if (_pip.onAction == _action) _pip.onAction = null;
    if (_surface != null && _pip.onSurfaceChanged == _surface!.apply) {
      _pip.onSurfaceChanged = null;
    }
    if (_pip.onDeactivated == _deactivated) _pip.onDeactivated = null;
    _handle = null;
    _store = null;
    _surface = null;
  }

  void _release() {
    final held = _handle;
    _teardown();
    held?.dispose();
  }

  void _action(String action) {
    final session = _handle?.session;
    if (session == null) return;
    switch (action) {
      case 'play':
        if (!session.player.state.playing) session.togglePlayback();
      case 'pause':
        if (session.player.state.playing) session.togglePlayback();
      case 'toggle':
        session.togglePlayback();
      case 'previous':
        unawaited(session.previous());
      case 'next':
        unawaited(session.next());
    }
  }

  void _sync() {
    _surface?.sync();
    _bindPlaying();
    final session = _handle?.session;
    final store = _store;
    if (session == null || store == null) return;
    _pip.inAppPlayback = store.playbackPreferences.inAppPictureInPicture;
    _pip.update(
      aspectRatio: session.aspectRatio,
      playing: session.player.state.playing,
      hasPrevious: session.hasPrevious,
      hasNext: session.hasNext,
      autoEnter: false,
    );
  }

  /// 会话换底层播放器（自动切集换 standby）后重新订阅播放状态。
  /// togglePlayback 触发 notify 时 mpv 的 state.playing 尚未翻转，
  /// 必须等 stream.playing 事件到达后再推送控制面板状态，
  /// 否则小窗播放/暂停按钮图标不会更新。
  void _bindPlaying() {
    final player = _handle?.session.player;
    if (player == null || identical(player, _bound)) return;
    _bound = player;
    unawaited(_playing?.cancel());
    _playing = player.stream.playing.listen((_) => _sync());
  }

  Future<void> _deactivated(bool restored) async {
    final handle = _handle;
    final store = _store;
    if (handle == null || store == null) return;
    if (!restored) {
      _release();
      return;
    }
    _teardown();
    final navigator = appNavigatorKey.currentState;
    if (navigator == null) {
      handle.dispose();
      return;
    }
    // 推入的 PlaybackPage 通过 adopt 收回 handle 并负责其释放。
    unawaited(
      navigator.push(
        MaterialPageRoute<void>(
          builder: (_) => PlaybackPage(store: store, handle: handle),
        ),
      ),
    );
  }
}
