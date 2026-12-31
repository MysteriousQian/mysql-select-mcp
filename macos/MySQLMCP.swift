import AppKit
import SwiftUI

private let executable = FileManager.default.homeDirectoryForCurrentUser
    .appendingPathComponent(".local/bin/mysql-readonly-mcp")

private struct Profile: Codable, Equatable, Identifiable {
    var project: String
    var site: String
    var aliases: [String]
    var address: String
    var database: String
    var user: String
    var utc_offset: String
    var tls_cert_sha256: String
    var disabled: Bool
    var version: String

    var id: String { "\(project)/\(site)" }
    static let blank = Profile(project: "", site: "", aliases: [], address: "127.0.0.1:3306",
        database: "", user: "reader", utc_offset: "+08:00", tls_cert_sha256: "", disabled: false, version: "")

    func request(_ action: String, original: Profile?, password: String) throws -> Data {
        var object: [String: Any] = ["action": action]
        if let original {
            object["original"] = original.id
            object["version"] = original.version
        }
        if action == "save" || action == "test" {
            var fields = try JSONSerialization.jsonObject(with: JSONEncoder().encode(self)) as! [String: Any]
            fields.removeValue(forKey: "version")
            fields["password"] = password
            object["profile"] = fields
        }
        return try JSONSerialization.data(withJSONObject: object)
    }
}

private struct Reply: Decodable {
    let items: [Profile]
    let error: String?
}

// Only the local helper receives the password, via an anonymous pipe.
private func runHelper(_ data: Data) throws -> Reply {
    let process = Process()
    let input = Pipe(), output = Pipe()
    process.executableURL = executable
    process.arguments = ["-manage"]
    process.standardInput = input
    process.standardOutput = output
    process.standardError = FileHandle.nullDevice
    try process.run()
    try input.fileHandleForWriting.write(contentsOf: data)
    try input.fileHandleForWriting.close()
    let response = output.fileHandleForReading.readDataToEndOfFile()
    process.waitUntilExit()
    guard process.terminationStatus == 0 else { throw CocoaError(.executableRuntimeMismatch) }
    return try JSONDecoder().decode(Reply.self, from: response)
}

private struct Field<Content: View>: View {
    let label: String
    let content: Content
    init(_ label: String, @ViewBuilder content: () -> Content) {
        self.label = label
        self.content = content()
    }
    var body: some View {
        VStack(alignment: .leading, spacing: 7) {
            Text(label).font(.system(size: 12, weight: .medium)).foregroundStyle(.secondary)
            content.textFieldStyle(.roundedBorder).controlSize(.large)
        }.frame(maxWidth: .infinity, alignment: .leading)
    }
}

private let accent = Color(red: 0.06, green: 0.43, blue: 0.64)

private struct SectionBlock<Content: View>: View {
    let label: String
    let icon: String
    let content: Content
    init(_ label: String, icon: String, @ViewBuilder content: () -> Content) {
        self.label = label
        self.icon = icon
        self.content = content()
    }
    var body: some View {
        VStack(alignment: .leading, spacing: 14) {
            Label(label, systemImage: icon).font(.system(size: 14, weight: .semibold)).foregroundStyle(.primary)
            content
        }
        .padding(18)
        .background(Color(nsColor: .controlBackgroundColor), in: RoundedRectangle(cornerRadius: 14))
        .overlay(RoundedRectangle(cornerRadius: 14).stroke(.quaternary))
    }
}

private struct Manager: View {
    @State private var profiles: [Profile] = []
    @State private var current: Profile?
    @State private var draft = Profile.blank
    @State private var aliasText = ""
    @State private var password = ""
    @State private var search = ""
    @State private var busy = false
    @State private var note = ""
    @State private var failed = false
    @State private var pending: (() -> Void)?
    @State private var discard = false
    @State private var remove = false
    @State private var loaded = false
    @State private var copied = false

    private var value: Profile {
        var v = draft
        v.aliases = aliasText.components(separatedBy: CharacterSet(charactersIn: ",，"))
            .map { $0.trimmingCharacters(in: .whitespacesAndNewlines) }.filter { !$0.isEmpty }
        v.site = v.site.trimmingCharacters(in: .whitespacesAndNewlines)
        v.project = v.project.trimmingCharacters(in: .whitespacesAndNewlines)
        v.address = v.address.trimmingCharacters(in: .whitespacesAndNewlines)
        v.database = v.database.trimmingCharacters(in: .whitespacesAndNewlines)
        v.user = v.user.trimmingCharacters(in: .whitespacesAndNewlines)
        v.utc_offset = v.utc_offset.trimmingCharacters(in: .whitespacesAndNewlines)
        v.tls_cert_sha256 = v.tls_cert_sha256.trimmingCharacters(in: .whitespacesAndNewlines)
        return v
    }
    private var dirty: Bool { value != (current ?? .blank) || !password.isEmpty }
    private var filtered: [Profile] {
        profiles.filter { search.isEmpty || ([$0.id, $0.database] + $0.aliases).joined(separator: " ").localizedCaseInsensitiveContains(search) }
    }
    private var projects: [String] { Array(Set(filtered.map(\.project))).sorted() }

    private func select(_ p: Profile?) {
        current = p
        draft = p ?? .blank
        aliasText = draft.aliases.joined(separator: ", ")
        password = ""
        note = ""
        failed = false
        copied = false
    }
    private func navigate(_ action: @escaping () -> Void) {
        if dirty { pending = action; discard = true } else { action() }
    }
    private func report(_ message: String, isError: Bool = false) {
        failed = isError
        note = message
    }
    private func perform(_ action: String) {
        guard !busy else { return }
        let v = value
        guard let data = try? v.request(action, original: current, password: password) else {
            report("无法读取表单。", isError: true); return
        }
        busy = true
        note = ""
        let selected = current?.id
        DispatchQueue.global(qos: .userInitiated).async {
            let response = try? runHelper(data)
            DispatchQueue.main.async {
                busy = false
                loaded = true
                guard let response else {
                    report("无法启动本机助手。请检查 mysql-readonly-mcp 是否已安装。", isError: true); return
                }
                if let err = response.error {
                    report(err, isError: true); return
                }
                profiles = response.items
                if action == "test" {
                    report("连接成功 · 已验证只读权限")
                } else if action == "remove" {
                    select(profiles.first)
                    report("已移出连接列表，本机保留了配置备份。")
                } else {
                    let ref = action == "save" ? v.id : selected
                    select(profiles.first(where: { $0.id == ref }) ?? profiles.first)
                    if action == "save" {
                        search = ""
                        report(v.disabled ? "已保存并停用此连接。" : "已验证并保存，下次 MCP 调用即可使用。")
                    }
                }
            }
        }
    }
    private func copyConfig(_ project: String) {
        let config: [String: Any] = [
            "mcpServers": ["mysql-readonly": ["command": executable.path, "args": ["-project", project]]]
        ]
        guard let raw = try? JSONSerialization.data(withJSONObject: config, options: [.prettyPrinted,.sortedKeys,.withoutEscapingSlashes]),
              let str = String(data: raw, encoding: .utf8) else { return }
        NSPasteboard.general.clearContents()
        NSPasteboard.general.setString(str, forType: .string)
        copied = true
        report("已复制项目「\(project)」的 MCP 配置，不含密码。")
    }

    private var sidebar: some View {
        VStack(alignment: .leading, spacing: 16) {
            HStack(spacing: 10) {
                Image(systemName: "cylinder.split.1x2.fill").font(.title2).foregroundStyle(.white)
                    .frame(width: 36,height: 36).background(accent.gradient, in: RoundedRectangle(cornerRadius: 10))
                VStack(alignment: .leading, spacing: 2) {
                    Text("MySQL MCP").font(.system(size: 16, weight: .semibold))
                    Text("本机连接管理").font(.caption).foregroundStyle(.secondary)
                }
                Spacer()
                Button { navigate { perform("list") } } label: { Image(systemName:"arrow.clockwise") }
                    .buttonStyle(.plain).help("刷新").accessibilityLabel("刷新")
            }
            TextField("搜索项目、连接或库名", text: $search).textFieldStyle(.roundedBorder).controlSize(.large)
            ScrollView {
                VStack(alignment:.leading,spacing:8) {
                    ForEach(projects,id:\.self) { project in
                        Text(project).font(.system(size: 12,weight:.semibold)).foregroundStyle(.secondary)
                            .padding(.horizontal,8).padding(.top,7)
                        ForEach(filtered.filter { $0.project == project }) { p in
                            Button {
                                if current?.id != p.id { navigate { select(p) } }
                            } label: {
                                HStack(spacing:10) {
                                    Image(systemName:p.disabled ? "pause.circle" : "externaldrive.connected.to.line.below")
                                        .font(.title3).foregroundStyle(p.disabled ? Color.secondary : accent)
                                    VStack(alignment:.leading,spacing:4) {
                                        Text(p.site).font(.system(size:14,weight:.medium)).lineLimit(1)
                                        Text(p.disabled ? "已停用" : p.database).font(.caption).foregroundStyle(.secondary).lineLimit(1)
                                    }
                                    Spacer()
                                }
                                .padding(11).contentShape(Rectangle())
                                .background(current?.id == p.id ? accent.opacity(0.14) : Color.clear, in: RoundedRectangle(cornerRadius:10))
                            }.buttonStyle(.plain)
                        }
                    }
                    if loaded && filtered.isEmpty {
                        Text(profiles.isEmpty ? "还没有连接，可在右侧填写。" : "没有匹配的连接。")
                            .font(.callout).foregroundStyle(.secondary).padding(6)
                    }
                }.frame(maxWidth:.infinity,alignment:.leading)
            }
            Divider()
            HStack {
                Text("\(profiles.count) 个连接").font(.caption).foregroundStyle(.secondary)
                Spacer()
                Button { navigate { select(nil) } } label: { Label("新建连接",systemImage:"plus") }
                    .keyboardShortcut("n").controlSize(.large)
            }
        }.padding(18).frame(width:258).background(.regularMaterial)
    }

    private var identity: some View {
        SectionBlock("项目与连接", icon:"folder") {
            HStack(spacing: 16) {
                Field("项目") {
                    HStack(spacing: 4) {
                        TextField("如 CRM", text:$draft.project)
                        if !profiles.isEmpty {
                            Menu {
                                ForEach(Array(Set(profiles.map(\.project))).sorted(),id:\.self) { project in
                                    Button(project) { draft.project=project }
                                }
                            } label: { Image(systemName:"chevron.down") }
                            .menuStyle(.borderlessButton).menuIndicator(.hidden).fixedSize().help("选择已有项目")
                        }
                    }
                }
                Field("连接名") { TextField("如 test 或 prod",text:$draft.site) }
            }
            HStack(spacing:16) {
                Field("别名（可选）") { TextField("多个名称用逗号分隔",text:$aliasText) }
                Field("时区 · UTC 偏移") { TextField("+08:00",text:$draft.utc_offset) }.frame(width:144)
            }
        }
    }
    private var database: some View {
        SectionBlock("MySQL 连接",icon:"server.rack") {
            HStack(spacing:16) {
                Field("主机与端口 / Socket 路径") { TextField("db.example.com:3306",text:$draft.address) }
                Field("数据库名") { TextField("数据库名称",text:$draft.database) }
            }
            HStack(spacing:16) {
                Field("只读账号") { TextField("reader",text:$draft.user) }
                Field("密码") { SecureField(current == nil ? "输入只读账号密码" : "留空沿用已保存的密码",text:$password) }
            }
            Field("TLS 服务器证书 SHA-256 指纹（可选）") {
                TextField("默认使用系统信任。自签名证书可粘贴完整指纹",text:$draft.tls_cert_sha256)
                    .font(.system(.body,design:.monospaced))
            }
            Label("凭据仅保存在本机。更换地址、库名、账号或证书时需重新输入密码。",systemImage:"lock.shield")
                .font(.caption).foregroundStyle(.secondary)
        }
    }

    private var editor: some View {
        VStack(spacing:0) {
            ScrollView {
                VStack(alignment:.leading,spacing:16) {
                    HStack {
                        VStack(alignment:.leading,spacing:5) {
                            Text(current == nil ? "新建连接" : "连接设置").font(.title.bold())
                            Text(current?.id ?? "填写只读账号后测试连接。").font(.subheadline).foregroundStyle(.secondary)
                        }
                        Spacer()
                        if let p = current {
                            Button {
                                copyConfig(p.project)
                            } label: { Label(copied ? "已复制" : "复制项目 MCP 配置",systemImage:copied ? "checkmark" : "doc.on.doc") }
                                .disabled(dirty).help("给其他客户端使用，仅开放当前项目的已启用连接")
                        }
                    }
                    identity
                    database
                    HStack {
                        Toggle("允许 MCP 使用此连接",isOn:Binding(get:{!draft.disabled},set:{draft.disabled = !$0}))
                            .toggleStyle(.switch).controlSize(.small)
                        Spacer()
                        if current != nil {
                            Button("移除连接",role:.destructive) { remove = true }
                                .buttonStyle(.plain).foregroundStyle(.red)
                        }
                    }.padding(.horizontal,4)
                }.frame(maxWidth:800).padding(26)
            }
            Divider()
            HStack(spacing:12) {
                if busy {
                    ProgressView().controlSize(.small)
                    Text("正在处理…").foregroundStyle(.secondary)
                } else if !note.isEmpty {
                    Text(note).font(.callout).foregroundStyle(failed ? Color.red : Color.secondary)
                        .fixedSize(horizontal:false,vertical:true).textSelection(.enabled)
                } else {
                    Text(dirty ? "有未保存的更改" : "仅执行只读查询").foregroundStyle(.secondary)
                }
                Spacer()
                Button("测试连接") { perform("test") }.fixedSize()
                Button(draft.disabled ? "保存停用" : "验证并保存") { perform("save") }
                    .buttonStyle(.borderedProminent).keyboardShortcut("s").fixedSize()
            }.controlSize(.large).padding(.horizontal,24).padding(.vertical,15)
        }
    }

    var body: some View {
        HStack(spacing:0) {
            sidebar
            Divider()
            editor
        }
        .frame(minWidth:910, minHeight:720)
        .tint(accent)
        .disabled(busy)
        .onAppear { if !loaded { perform("list") } }
        .onChange(of:value) { _,_ in if dirty { note=""; copied=false } }
        .onChange(of:password) { _,_ in if dirty { note="" } }
        .alert("放弃未保存的更改？",isPresented:$discard) {
            Button("取消",role:.cancel) { pending=nil }
            Button("放弃更改",role:.destructive) { let action=pending; pending=nil; action?() }
        }
        .alert("移除这个连接？",isPresented:$remove) {
            Button("取消",role:.cancel) {}
            Button("移除",role:.destructive) { perform("remove") }
        } message: { Text("本机会保留配置备份。不会更改数据库或账号。") }
    }
}

@main
struct MySQLMCPApp: App {
    var body: some Scene {
        Window("MySQL MCP",id:"manager") {
            Manager()
        }
        .defaultSize(width:1000,height:770)
        .windowResizability(.contentMinSize)
        .commands { CommandGroup(replacing:.newItem) {} }
    }
}
