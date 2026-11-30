
import { FlutterAbility, FlutterEngine } from '@ohos/flutter_ohos';
import { GeneratedPluginRegistrant } from '../plugins/GeneratedPluginRegistrant';
import { MediaControls } from './MediaControls';
import { PictureInPicture } from './PictureInPicture';

export default class EntryAbility extends FlutterAbility {
  private mediaControls: MediaControls | null = null;
  private pictureInPicture: PictureInPicture | null = null;

  configureFlutterEngine(flutterEngine: FlutterEngine) {
    super.configureFlutterEngine(flutterEngine)
    GeneratedPluginRegistrant.registerWith(flutterEngine)
    if (this.mediaControls == null) {
      this.mediaControls = new MediaControls(flutterEngine.dartExecutor, this)
    }
    if (this.pictureInPicture == null) {
      this.pictureInPicture = new PictureInPicture(flutterEngine.dartExecutor, this)
    }
  }
}
