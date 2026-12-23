import { UIAbility } from '@kit.AbilityKit'
import { window } from '@kit.ArkUI'
import wespeak from 'libwespeak.so'

export default class EntryAbility extends UIAbility {
  onWindowStageCreate(stage: window.WindowStage): void {
    stage.loadContent('pages/Index')
  }

  onBackground(): void {
    wespeak.stop()
  }

  onDestroy(): void {
    wespeak.stop()
  }
}
