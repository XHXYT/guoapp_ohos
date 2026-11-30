import { PiPWindow, typeNode, UIContext, window } from '@kit.ArkUI';
import { UIAbility } from '@kit.AbilityKit';
import {
  Any,
  BinaryMessenger,
  Log,
  MethodCall,
  MethodCallHandler,
  MethodChannel,
  MethodResult,
} from '@ohos/flutter_ohos';

const TAG: string = 'PictureInPicture';

/**
 * 鸿蒙侧 duanju/device 通道画中画实现：
 * typeNode XComponent 方案创建 PiP 窗口，mpv 通过 wid 切换渲染到 PiP surface。
 * 协议与 Android 端 MainActivity.kt 对齐。
 */
// 框架触发 XComponentController 回调时实例字段可能丢失（owner 为 null），
// 用模块级引用兜底，保证尺寸事件一定送达 PictureInPicture。
let sharedPip: PictureInPicture | null = null;

class PiPSurfaceController extends XComponentController {
  private owner: PictureInPicture | null = null;

  setOwner(owner: PictureInPicture): void {
    this.owner = owner;
  }

  onSurfaceCreated(surfaceId: string): void {
    Log.w(TAG, `onSurfaceCreated sid=${surfaceId}`);
    const target: PictureInPicture | null = this.owner ?? sharedPip;
    target?.onPipSurface(surfaceId, 0, 0);
  }

  onSurfaceChanged(surfaceId: string, rect: SurfaceRect): void {
    Log.w(TAG, `onSurfaceChanged sid=${surfaceId} rect=${rect.surfaceWidth}x${rect.surfaceHeight}`);
    const target: PictureInPicture | null = this.owner ?? sharedPip;
    target?.onPipSurface(surfaceId, rect.surfaceWidth, rect.surfaceHeight);
  }
}

export class PictureInPicture implements MethodCallHandler {
  private channel: MethodChannel;
  private ability: UIAbility;
  private surfaceController: PiPSurfaceController = new PiPSurfaceController();
  private contentNode: typeNode.XComponent | null = null;
  private controller: PiPWindow.PiPController | null = null;
  private creating: boolean = false;
  private active: boolean = false;
  private width: number = 16;
  private height: number = 9;
  private playing: boolean = false;
  private hasPrevious: boolean = false;
  private hasNext: boolean = false;
  private autoEnter: boolean = false;

  constructor(messenger: BinaryMessenger, ability: UIAbility) {
    this.ability = ability;
    this.surfaceController.setOwner(this);
    sharedPip = this;
    this.channel = new MethodChannel(messenger, 'duanju/device');
    this.channel.setMethodCallHandler(this);
  }

  onMethodCall(call: MethodCall, result: MethodResult): void {
    switch (call.method) {
      case 'pictureInPictureStatus':
        result.success(this.status());
        break;
      case 'enterPictureInPicture':
        this.enter(
          PictureInPicture.number(call.argument('width'), 16),
          PictureInPicture.number(call.argument('height'), 9),
          result,
        );
        break;
      case 'updatePictureInPicture':
        if (call.args == null) {
          this.clear(result);
        } else {
          this.update(call, result);
        }
        break;
      default:
        result.notImplemented();
        break;
    }
  }

  private supported(): boolean {
    return canIUse('SystemCapability.Window.SessionManager') && PiPWindow.isPiPEnabled();
  }

  private status(): Map<string, Object> {
    const map: Map<string, Object> = new Map();
    map.set('supported', this.supported());
    map.set('active', this.active);
    return map;
  }

  private async ensureController(): Promise<PiPWindow.PiPController | null> {
    if (this.controller != null) {
      return this.controller;
    }
    if (this.creating || !this.supported()) {
      return null;
    }
    this.creating = true;
    try {
      const main = await window.getLastWindow(this.ability.context);
      const uiContext: UIContext = main.getUIContext();
      const options: XComponentOptions = {
        type: XComponentType.SURFACE,
        controller: this.surfaceController,
      };
      const node = typeNode.createNode(uiContext, 'XComponent', options);
      this.contentNode = node;
      const config: PiPWindow.PiPConfiguration = {
        context: this.ability.context,
        componentController: this.surfaceController,
        templateType: PiPWindow.PiPTemplateType.VIDEO_PLAY,
        contentWidth: this.width > 0 ? this.width : 16,
        contentHeight: this.height > 0 ? this.height : 9,
        controlGroups: [PiPWindow.VideoPlayControlGroup.VIDEO_PREVIOUS_NEXT],
      };
      const controller = await PiPWindow.create(config, node);
      controller.on('stateChange', (state: PiPWindow.PiPState) => this.onState(state));
      controller.on('controlEvent', (event: PiPWindow.ControlEventParam) => this.onControl(event));
      this.controller = controller;
      Log.i(TAG, 'PiP controller created');
    } catch (error) {
      Log.e(TAG, `create PiP failed: ${JSON.stringify(error)}`);
    }
    this.creating = false;
    return this.controller;
  }

  private async enter(width: number, height: number, result: MethodResult): Promise<void> {
    if (width > 0) {
      this.width = width;
    }
    if (height > 0) {
      this.height = height;
    }
    const controller = await this.ensureController();
    if (controller == null) {
      result.success(this.status());
      return;
    }
    this.applyControls(controller);
    try {
      await controller.startPiP();
      const map = this.status();
      map.set('requested', true);
      result.success(map);
    } catch (error) {
      Log.e(TAG, `startPiP failed: ${JSON.stringify(error)}`);
      const map = this.status();
      map.set('requested', false);
      result.success(map);
    }
  }

  private async update(call: MethodCall, result: MethodResult): Promise<void> {
    this.width = PictureInPicture.number(call.argument('width'), this.width);
    this.height = PictureInPicture.number(call.argument('height'), this.height);
    this.playing = call.argument('playing') === true;
    this.hasPrevious = call.argument('hasPrevious') === true;
    this.hasNext = call.argument('hasNext') === true;
    const autoEnter = call.argument('autoEnter') === true;
    result.success(null);
    if (!autoEnter && this.controller == null) {
      return;
    }
    const controller = await this.ensureController();
    if (controller == null) {
      return;
    }
    try {
      controller.updateContentSize(this.width, this.height);
    } catch (error) {
      Log.e(TAG, `updateContentSize failed: ${JSON.stringify(error)}`);
    }
    this.applyControls(controller);
    if (autoEnter !== this.autoEnter) {
      this.autoEnter = autoEnter;
      try {
        controller.setAutoStartEnabled(autoEnter);
      } catch (error) {
        Log.e(TAG, `setAutoStartEnabled failed: ${JSON.stringify(error)}`);
      }
    }
  }

  private async clear(result: MethodResult): Promise<void> {
    result.success(null);
    this.autoEnter = false;
    const controller = this.controller;
    if (controller == null) {
      return;
    }
    try {
      controller.setAutoStartEnabled(false);
    } catch (error) {
      Log.e(TAG, `setAutoStartEnabled failed: ${JSON.stringify(error)}`);
    }
    if (this.active) {
      try {
        await controller.stopPiP();
      } catch (error) {
        Log.e(TAG, `stopPiP failed: ${JSON.stringify(error)}`);
      }
    }
  }

  private applyControls(controller: PiPWindow.PiPController): void {
    try {
      controller.updatePiPControlStatus(
        PiPWindow.PiPControlType.VIDEO_PLAY_PAUSE,
        this.playing
          ? PiPWindow.PiPControlStatus.PLAY
          : PiPWindow.PiPControlStatus.PAUSE,
      );
      controller.setPiPControlEnabled(PiPWindow.PiPControlType.VIDEO_PREVIOUS, this.hasPrevious);
      controller.setPiPControlEnabled(PiPWindow.PiPControlType.VIDEO_NEXT, this.hasNext);
    } catch (error) {
      Log.e(TAG, `applyControls failed: ${JSON.stringify(error)}`);
    }
  }

  private onState(state: PiPWindow.PiPState): void {
    Log.w(TAG, `onState: ${state.toString()} active=${this.active}`);
    if (state === PiPWindow.PiPState.STARTED) {
      this.active = true;
      this.sendChanged(false);
      return;
    }
    if (state === PiPWindow.PiPState.ABOUT_TO_RESTORE) {
      if (!this.active) {
        return;
      }
      this.active = false;
      this.sendChanged(true);
      return;
    }
    if (
      state === PiPWindow.PiPState.ABOUT_TO_STOP ||
      state === PiPWindow.PiPState.STOPPED
    ) {
      if (!this.active) {
        return;
      }
      this.active = false;
      this.sendChanged(false);
    }
  }

  onPipSurface(surfaceId: string, width: number, height: number): void {
    Log.w(TAG, `onPipSurface sid=${surfaceId} w=${width} h=${height} active=${this.active}`);
    if (!this.active || surfaceId.length === 0) {
      return;
    }
    const args: Map<string, Object> = new Map();
    args.set('active', true);
    args.set('surfaceId', surfaceId);
    if (width > 0 && height > 0) {
      args.set('width', width);
      args.set('height', height);
    }
    this.channel.invokeMethod('pictureInPictureChanged', args);
  }

  private sendChanged(restore: boolean): void {
    const args: Map<string, Object> = new Map();
    args.set('active', this.active);
    if (this.active) {
      try {
        const surfaceId = this.surfaceController.getXComponentSurfaceId();
        if (surfaceId.length > 0) {
          args.set('surfaceId', surfaceId);
          const rect = this.surfaceController.getXComponentSurfaceRect();
          args.set('width', rect.surfaceWidth);
          args.set('height', rect.surfaceHeight);
        }
      } catch (error) {
        Log.e(TAG, `getSurface failed: ${JSON.stringify(error)}`);
      }
    } else if (restore) {
      args.set('restore', true);
    }
    Log.w(TAG, `sendChanged active=${this.active} restore=${restore} args=${JSON.stringify(args)}`);
    this.channel.invokeMethod('pictureInPictureChanged', args);
  }

  private onControl(event: PiPWindow.ControlEventParam): void {
    let action = '';
    if (event.controlType === PiPWindow.PiPControlType.VIDEO_PLAY_PAUSE) {
      if (event.status === undefined) {
        action = 'toggle';
      } else {
        action =
          event.status === PiPWindow.PiPControlStatus.PLAY ? 'play' : 'pause';
      }
    } else if (event.controlType === PiPWindow.PiPControlType.VIDEO_PREVIOUS) {
      action = 'previous';
    } else if (event.controlType === PiPWindow.PiPControlType.VIDEO_NEXT) {
      action = 'next';
    }
    if (action.length === 0) {
      return;
    }
    const args: Map<string, Object> = new Map();
    args.set('action', action);
    this.channel.invokeMethod('pictureInPictureAction', args);
  }

  private static number(value: Any, fallback: number): number {
    if (typeof value === 'number' && value > 0) {
      return value;
    }
    return fallback;
  }
}
