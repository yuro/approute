import Foundation

enum APIError: LocalizedError, Equatable {
    case notInstalled(String)
    case permissionDenied(String)
    case serviceUnavailable(String)
    case server(String)
    case invalidResponse(String)

    var errorDescription: String? {
        switch self {
        case .notInstalled(let message),
             .permissionDenied(let message),
             .serviceUnavailable(let message),
             .server(let message),
             .invalidResponse(let message):
            return message
        }
    }
}

final class APIClient {
    let baseURL: URL
    let tokenPath: String
    private let session: URLSession
    private let decoder: JSONDecoder
    private let encoder: JSONEncoder

    init() {
        let env = ProcessInfo.processInfo.environment
        var addr = env["APPROUTE_CONTROL_ADDR"] ?? "127.0.0.1:52731"
        if !addr.contains("://") {
            addr = "http://" + addr
        }
        self.baseURL = URL(string: addr) ?? URL(string: "http://127.0.0.1:52731")!
        if let tokenPath = env["APPROUTE_TOKEN_PATH"], !tokenPath.isEmpty {
            self.tokenPath = tokenPath
        } else if let dir = env["APPROUTE_CONFIG_DIR"], !dir.isEmpty {
            self.tokenPath = (dir as NSString).appendingPathComponent("token")
        } else {
            self.tokenPath = "/Library/Application Support/AppRoute/token"
        }

        let configuration = URLSessionConfiguration.ephemeral
        configuration.timeoutIntervalForRequest = 60
        configuration.timeoutIntervalForResource = 65
        configuration.connectionProxyDictionary = [:]
        configuration.requestCachePolicy = .reloadIgnoringLocalCacheData
        self.session = URLSession(configuration: configuration)

        let decoder = JSONDecoder()
        decoder.keyDecodingStrategy = .convertFromSnakeCase
        self.decoder = decoder

        let encoder = JSONEncoder()
        encoder.keyEncodingStrategy = .convertToSnakeCase
        self.encoder = encoder
    }

    func fetchStatus() async throws -> AppStatus {
        try await request("GET", "/api/status")
    }

    func fetchConfig() async throws -> AppConfig {
        try await request("GET", "/api/config")
    }

    func updateConfig(_ config: AppConfig) async throws -> AppConfig {
        let data = try encoder.encode(config)
        return try await request("PUT", "/api/config", body: data)
    }

    func start() async throws -> AppStatus {
        try await request("POST", "/api/start", body: Data())
    }

    func stop() async throws -> AppStatus {
        try await request("POST", "/api/stop", body: Data())
    }

    func reload() async throws -> AppStatus {
        try await request("POST", "/api/reload", body: Data())
    }

    func fetchConnections() async throws -> ConnectionsResponse {
        try await request("GET", "/api/connections")
    }

    func fetchDoctor() async throws -> DoctorResult {
        try await request("GET", "/api/doctor")
    }

    func fetchLogs(lines: Int = 300) async throws -> [String] {
        let response: LogsResponse = try await request("GET", "/api/logs?lines=\(lines)")
        return response.lines
    }

    private func readToken() throws -> String {
        do {
            let data = try Data(contentsOf: URL(fileURLWithPath: tokenPath))
            let token = String(decoding: data, as: UTF8.self)
                .trimmingCharacters(in: .whitespacesAndNewlines)
            guard !token.isEmpty else {
                throw APIError.permissionDenied("控制令牌为空：\(tokenPath)")
            }
            return token
        } catch let error as APIError {
            throw error
        } catch let error as NSError {
            if error.domain == NSCocoaErrorDomain && error.code == NSFileReadNoSuchFileError {
                throw APIError.notInstalled("后台服务尚未安装（未找到控制令牌 \(tokenPath)）。点击“安装并启动后台服务”即可。")
            }
            if error.domain == NSCocoaErrorDomain && error.code == NSFileReadNoPermissionError {
                throw APIError.permissionDenied("当前用户无法读取控制令牌，请确认已加入 admin 组，或重新安装后台服务。")
            }
            throw APIError.permissionDenied("无法读取控制令牌 \(tokenPath)：\(error.localizedDescription)")
        }
    }

    private func request<T: Decodable>(
        _ method: String,
        _ path: String,
        body: Data? = nil
    ) async throws -> T {
        let token = try readToken()
        guard let url = URL(string: path, relativeTo: baseURL)?.absoluteURL else {
            throw APIError.invalidResponse("控制接口地址无效：\(baseURL.absoluteString)")
        }
        var request = URLRequest(url: url)
        request.httpMethod = method
        request.setValue("Bearer \(token)", forHTTPHeaderField: "Authorization")
        request.setValue("application/json", forHTTPHeaderField: "Accept")
        request.httpBody = body
        if body != nil {
            request.setValue("application/json", forHTTPHeaderField: "Content-Type")
        }

        let data: Data
        let response: URLResponse
        do {
            (data, response) = try await session.data(for: request)
        } catch let error as URLError {
            switch error.code {
            case .cannotConnectToHost, .networkConnectionLost, .cannotFindHost, .dnsLookupFailed:
                throw APIError.serviceUnavailable("无法连接后台服务 \(baseURL.absoluteString)。请确认服务已启动，或重新安装。")
            case .timedOut:
                throw APIError.serviceUnavailable("后台服务响应超时。")
            default:
                throw APIError.serviceUnavailable("连接后台服务失败：\(error.localizedDescription)")
            }
        } catch {
            throw APIError.serviceUnavailable("连接后台服务失败：\(error.localizedDescription)")
        }

        guard let http = response as? HTTPURLResponse else {
            throw APIError.invalidResponse("后台服务返回了无效响应。")
        }
        if (200..<300).contains(http.statusCode) {
            do {
                return try decoder.decode(T.self, from: data)
            } catch {
                throw APIError.invalidResponse("解析服务响应失败：\(error.localizedDescription)")
            }
        }
        if let errorBody = try? decoder.decode(APIErrorBody.self, from: data), !errorBody.error.isEmpty {
            if http.statusCode == 401 {
                throw APIError.permissionDenied("控制令牌无效，请重新安装后台服务。")
            }
            throw APIError.server(errorBody.error)
        }
        throw APIError.server("后台服务返回 HTTP \(http.statusCode)")
    }
}
