import { abilityAccessCtrl, common } from '@kit.AbilityKit'
import wespeak from 'libwespeak.so'

interface VoiceRequest {
  op: string
  sessionId?: string
  configDir?: string
  address?: string
  nickname?: string
  password?: string
  microphone?: boolean
  muted?: boolean
  channelId?: string
}

interface Channel {
  id: string
  name: string
  depth: number
  count: number
  locked: boolean
}

interface Member {
  id: string
  name: string
  talking: boolean
  muted: boolean
  self: boolean
}

interface VoiceState {
  ok: boolean
  error: string
  sessionId: string
  connected: boolean
  server: string
  channelId: string
  channelName: string
  channels: Channel[]
  members: Member[]
  inputMuted: boolean
  microphone: boolean
  output: boolean
}

function offline(): VoiceState {
  return {
    ok: false, error: '', sessionId: '', connected: false, server: '', channelId: '',
    channelName: '', channels: [], members: [], inputMuted: true, microphone: false, output: false
  }
}

const BLUE: string = '#2563EB'
const INK: string = '#141B29'
const MUTED: string = '#53627A'
const PAPER: string = '#F4F6FA'
const TINT: string = '#E8EFFF'
const GREEN: string = '#047857'
const RED: string = '#B91C1C'

@Entry
@Component
struct Index {
  @State private state: VoiceState = offline()
  @State private address: string = ''
  @State private nickname: string = ''
  @State private password: string = ''
  @State private requestMic: boolean = false
  @State private busy: boolean = false
  @State private error: string = ''
  @State private showChannels: boolean = false
  @State private targetId: string = ''
  @State private targetName: string = ''
  @State private channelPassword: string = ''
  private generation: number = 0
  private timer: number = -1
  private lastSnapshot: string = ''

  onPageHide(): void {
    this.leave()
  }

  onBackPress(): boolean {
    if (this.targetId.length > 0 && !this.busy) {
      this.clearTarget()
      return true
    }
    if (this.busy || this.state.connected) {
      this.leave()
      return true
    }
    return false
  }

  private clearTarget(): void {
    this.channelPassword = ''
    this.targetId = ''
    this.targetName = ''
    this.error = ''
  }

  // A user action supersedes any older poll, including one awaiting a native reply.
  private nextGeneration(): number {
    if (this.timer !== -1) {
      clearTimeout(this.timer)
      this.timer = -1
    }
    this.generation++
    return this.generation
  }

  private leave(reason: string = ''): void {
    this.nextGeneration()
    wespeak.stop()
    this.lastSnapshot = ''
    this.state = offline()
    this.clearTarget()
    this.requestMic = false
    this.password = ''
    this.showChannels = false
    this.busy = false
    this.error = reason
  }

  private async connect(): Promise<void> {
    if (this.busy || this.state.connected) {
      return
    }
    const address = this.address.trim()
    const nickname = this.nickname.trim()
    if (address.length === 0 || nickname.length === 0) {
      this.error = address.length === 0 ? '请输入服务器地址' : '请输入昵称'
      return
    }
    const context = this.getUIContext().getHostContext() as common.UIAbilityContext
    if (!context) {
      this.error = '应用尚未就绪，请稍后重试'
      return
    }
    const generation = this.nextGeneration()
    this.busy = true
    this.error = ''
    let microphone = false
    if (this.requestMic) {
      try {
        const result = await abilityAccessCtrl.createAtManager()
          .requestPermissionsFromUser(context, ['ohos.permission.MICROPHONE'])
        microphone = result.authResults[0] === abilityAccessCtrl.GrantStatus.PERMISSION_GRANTED
      } catch {
        microphone = false
      }
    }
    // The page may have been hidden or the attempt canceled during the permission prompt.
    if (generation !== this.generation) {
      return
    }
    const req: VoiceRequest = {
      op: 'connect', configDir: context.filesDir, address: address, nickname: nickname,
      password: this.password, microphone: microphone
    }
    this.password = ''
    await this.exchange(req, generation)
  }

  private act(req: VoiceRequest): void {
    if (!this.state.connected || this.busy) {
      return
    }
    this.busy = true
    this.error = ''
    req.sessionId = this.state.sessionId
    this.exchange(req, this.nextGeneration())
  }

  private async exchange(req: VoiceRequest, generation: number): Promise<void> {
    try {
      const raw = await wespeak.call(JSON.stringify(req))
      if (generation !== this.generation) {
        return
      }
      // Most foreground polls are unchanged. Avoid rebuilding the entire channel
      // tree on each tick, but always process the result of an explicit action.
      if (req.op !== 'state' || raw !== this.lastSnapshot) {
        const next: VoiceState = JSON.parse(raw) as VoiceState
        if (!next.connected || !next.sessionId || (req.sessionId !== undefined && req.sessionId !== next.sessionId)) {
          this.leave(next.error || '连接已断开，请重新连接')
          return
        }
        if (!next.ok) {
          this.error = next.error || '操作失败，请重试'
        } else if (req.op === 'join' || (this.targetId.length > 0 && next.channelId === this.targetId)) {
          this.clearTarget()
          this.showChannels = false
        }
        this.lastSnapshot = raw
        this.state = next
      }
      this.busy = false
      // Schedule only after completion so slow responses never pile up.
      this.timer = setTimeout(() => {
        if (generation === this.generation) {
          this.exchange({ op: 'state', sessionId: this.state.sessionId }, generation)
        }
      }, 400)
    } catch {
      if (generation === this.generation) {
        this.leave('语音服务暂时不可用，请重新连接')
      }
    }
  }

  private choose(channel: Channel): void {
    if (this.busy || channel.id === this.state.channelId) {
      return
    }
    if (channel.locked) {
      this.clearTarget()
      this.targetId = channel.id
      this.targetName = channel.name
      return
    }
    this.act({ op: 'join', channelId: channel.id, password: '' })
  }

  @Builder
  brand() {
    Row({ space: 10 }) {
      Row({ space: 3 }) {
        Column().width(3).height(10).borderRadius(2).backgroundColor(Color.White)
        Column().width(3).height(22).borderRadius(2).backgroundColor(Color.White)
        Column().width(3).height(16).borderRadius(2).backgroundColor(Color.White)
        Column().width(3).height(8).borderRadius(2).backgroundColor(Color.White)
      }
      .width(38).height(38).justifyContent(FlexAlign.Center).borderRadius(12).backgroundColor(BLUE)
      Text('WeSpeak').fontSize(22).fontWeight(FontWeight.Bold).fontColor(INK).layoutWeight(1)
      if (this.state.connected) {
        Text('已连接').fontColor(GREEN).fontSize(13).backgroundColor('#DDF6EC')
          .padding({ left: 10, right: 10, top: 5, bottom: 5 }).borderRadius(16)
      }
    }.width('100%').padding({ top: 16, bottom: 16 })
  }

  @Builder
  fieldLabel(title: string) {
    Text(title).fontColor(INK).fontWeight(FontWeight.Medium).fontSize(14).margin({ bottom: 7 })
  }

  @Builder
  warning() {
    if (this.error.length > 0) {
      Text(this.error).fontSize(14).fontColor(RED).width('100%').margin({ top: 8, bottom: 8 })
    }
  }

  @Builder
  welcome() {
    Scroll() {
      Column() {
        Text('加入语音').fontSize(26).fontWeight(FontWeight.Bold).fontColor(INK)
        Text('保持应用在前台，切到后台或锁屏会断开连接。')
          .fontSize(14).fontColor(MUTED).margin({ top: 6, bottom: 22 })
        this.fieldLabel('服务器地址')
        TextInput({ text: this.address, placeholder: 'voice.example.com:9987' })
          .onChange((value: string) => { this.address = value })
          .enabled(!this.busy).height(46).borderRadius(12).backgroundColor(PAPER).fontColor(INK)
          .placeholderColor(MUTED).margin({ bottom: 16 })
        this.fieldLabel('昵称')
        TextInput({ text: this.nickname, placeholder: '其他成员看到的名字' })
          .onChange((value: string) => { this.nickname = value })
          .enabled(!this.busy).height(46).borderRadius(12).backgroundColor(PAPER).fontColor(INK)
          .placeholderColor(MUTED).margin({ bottom: 16 })
        this.fieldLabel('服务器密码')
        TextInput({ text: this.password, placeholder: '选填' })
          .onChange((value: string) => { this.password = value })
          .enabled(!this.busy).height(46).borderRadius(12).backgroundColor(PAPER).fontColor(INK)
          .placeholderColor(MUTED).type(InputType.Password).enableAutoFill(false)
        Row({ space: 8 }) {
          Column({ space: 4 }) {
            Text('连接后开麦').fontSize(16).fontColor(INK).fontWeight(FontWeight.Medium)
            Text(this.requestMic ? '未授予麦克风权限时仅收听' : '默认仅收听，不使用麦克风')
              .fontSize(13).fontColor(MUTED)
          }.alignItems(HorizontalAlign.Start).layoutWeight(1)
          Toggle({ type: ToggleType.Switch, isOn: this.requestMic }).selectedColor(BLUE)
            .enabled(!this.busy).accessibilityText('连接后开麦')
            .onChange((value: boolean) => { this.requestMic = value })
        }.width('100%').margin({ top: 16, bottom: 16 })
        this.warning()
        if (this.busy) {
          Button('取消连接').width('100%').height(48).backgroundColor(TINT).fontColor(BLUE)
            .onClick(() => { this.leave() })
        } else {
          Button('连接服务器').width('100%').height(48).backgroundColor(BLUE).fontColor(Color.White)
            .onClick(() => { this.connect() })
        }
      }
      .width('100%').padding(20).alignItems(HorizontalAlign.Start)
      .backgroundColor(Color.White).borderRadius(20)
    }.width('100%').layoutWeight(1).align(Alignment.Top)
  }

  @Builder
  passwordPrompt() {
    Scroll() {
      Column({ space: 14 }) {
        Text(this.targetName).fontSize(20).fontColor(INK).fontWeight(FontWeight.Bold)
          .maxLines(2).textOverflow({ overflow: TextOverflow.Ellipsis })
        TextInput({ text: this.channelPassword, placeholder: '请输入频道密码' })
          .type(InputType.Password).enableAutoFill(false).enabled(!this.busy).height(46)
          .backgroundColor(PAPER).fontColor(INK).placeholderColor(MUTED).borderRadius(12)
          .onChange((value: string) => { this.channelPassword = value })
        this.warning()
        Row({ space: 10 }) {
          Button('取消').fontColor(BLUE).backgroundColor(TINT).layoutWeight(1).enabled(!this.busy)
            .onClick(() => { this.clearTarget() })
          Button('加入频道').fontColor(Color.White).backgroundColor(BLUE).layoutWeight(1).enabled(!this.busy)
            .onClick(() => {
              this.act({ op: 'join', channelId: this.targetId, password: this.channelPassword })
              this.channelPassword = ''
            })
        }.width('100%')
      }.alignItems(HorizontalAlign.Start).width('100%').padding(18).backgroundColor(Color.White).borderRadius(20)
    }.width('100%').layoutWeight(1).align(Alignment.Top)
  }

  @Builder
  channelRow(channel: Channel) {
    Row({ space: 10 }) {
      Text('#').fontColor(BLUE).fontWeight(FontWeight.Bold).fontSize(17)
        .margin({ left: Math.min(channel.depth, 3) * 8 })
      Column({ space: 3 }) {
        Text(channel.name).fontSize(16).fontColor(INK).maxLines(1).textOverflow({ overflow: TextOverflow.Ellipsis })
        Text(channel.count + ' 人' + (channel.locked ? ' · 需要密码' : '')).fontSize(13).fontColor(MUTED)
      }.alignItems(HorizontalAlign.Start).layoutWeight(1)
      if (this.state.channelId === channel.id) {
        Text('当前').fontSize(14).fontColor(GREEN).padding(10)
      } else {
        Button('加入').height(40).fontSize(14).fontColor(BLUE).backgroundColor(TINT)
          .enabled(!this.busy).accessibilityText('加入' + channel.name)
          .onClick(() => { this.choose(channel) })
      }
    }.width('100%').padding(12)
  }

  @Builder
  memberRow(member: Member) {
    Row({ space: 10 }) {
      Text(member.name.substring(0, 1)).fontWeight(FontWeight.Bold).fontSize(16)
        .textAlign(TextAlign.Center).width(36).height(36).borderRadius(18)
        .backgroundColor(member.talking ? '#DDF6EC' : TINT).fontColor(member.talking ? GREEN : BLUE)
      Text(member.name).fontSize(16).fontColor(INK).layoutWeight(1)
        .maxLines(1).textOverflow({ overflow: TextOverflow.Ellipsis })
      if (member.self) {
        Text('我').fontColor(BLUE).fontSize(13)
      }
      if (member.talking) {
        Text('正在讲话').fontColor(GREEN).fontSize(13)
      } else if (member.muted) {
        Text('已闭麦').fontColor(MUTED).fontSize(13)
      }
    }.width('100%').padding(12)
  }

  @Builder
  room() {
    Text(this.state.server || this.address).fontColor(MUTED).fontSize(14).maxLines(1)
      .textOverflow({ overflow: TextOverflow.Ellipsis })
    Text(this.state.channelName || '当前频道').fontWeight(FontWeight.Bold).fontColor(INK).fontSize(24)
      .maxLines(1).textOverflow({ overflow: TextOverflow.Ellipsis }).margin({ top: 4, bottom: 12 })
    Row({ space: 6 }) {
      Button('成员 ' + this.state.members.length).layoutWeight(1).height(40).fontSize(15)
        .fontColor(this.showChannels ? MUTED : Color.White).backgroundColor(this.showChannels ? PAPER : BLUE)
        .onClick(() => { this.showChannels = false })
      Button('频道 ' + this.state.channels.length).layoutWeight(1).height(40).fontSize(15)
        .fontColor(this.showChannels ? Color.White : MUTED).backgroundColor(this.showChannels ? BLUE : PAPER)
        .onClick(() => { this.showChannels = true })
    }.width('100%').margin({ bottom: 10 })
    this.warning()
    List() {
      if (this.showChannels) {
        ForEach(this.state.channels, (channel: Channel) => {
          ListItem() {
            this.channelRow(channel)
          }
        }, (channel: Channel) => JSON.stringify(channel) + (channel.id === this.state.channelId ? '*' : ''))
      } else {
        ForEach(this.state.members, (member: Member) => {
          ListItem() {
            this.memberRow(member)
          }
        }, (member: Member) => JSON.stringify(member))
      }
    }.width('100%').layoutWeight(1).backgroundColor(Color.White).borderRadius(16)
      .divider({ strokeWidth: 1, color: '#E7ECF4', startMargin: 12, endMargin: 12 })
  }

  @Builder
  controls() {
    if (!this.state.output) {
      Text('音频输出不可用，请检查设备后重新连接').fontColor(RED).fontSize(13).margin({ top: 8 })
    }
    if (!this.state.microphone) {
      Text('仅收听。如需发言，请退出后选择开麦并授权。')
        .fontColor(MUTED).fontSize(13).margin({ top: 8 })
    }
    Row({ space: 12 }) {
      if (this.state.microphone) {
        Button(this.state.inputMuted ? '开麦' : '闭麦').fontColor(Color.White).backgroundColor(BLUE)
          .layoutWeight(1).height(46).enabled(!this.busy)
          .onClick(() => { this.act({ op: 'mute', muted: !this.state.inputMuted }) })
      }
      Button('退出通话').layoutWeight(1).height(46).fontColor(RED).backgroundColor('#FEE8EA')
        .onClick(() => { this.leave() })
    }.width('100%').margin({ top: 12 })
  }

  build() {
    Column() {
      Column() {
        this.brand()
        if (this.state.connected) {
          if (this.targetId.length > 0) {
            this.passwordPrompt()
          } else {
            this.room()
          }
          this.controls()
        } else {
          this.welcome()
        }
      }
      .width('100%').constraintSize({ maxWidth: 580 }).height('100%').alignItems(HorizontalAlign.Start)
      .padding({ left: 16, right: 16, bottom: 16 })
    }.width('100%').height('100%').backgroundColor(PAPER)
  }
}
