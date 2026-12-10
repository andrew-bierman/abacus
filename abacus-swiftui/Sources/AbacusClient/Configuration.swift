import Foundation

/// Typed errors thrown when validating `AbacusConfiguration`.
public enum ConfigurationError: Error, LocalizedError, Equatable, Sendable {
    case emptyPath
    case relativePath(String)
    case binaryNotFound(String)
    case binaryNotExecutable(String)

    public var errorDescription: String? {
        switch self {
        case .emptyPath:
            return "Abacus binary path must not be empty."
        case .relativePath(let path):
            return "Abacus binary path must be an absolute path: \(path)"
        case .binaryNotFound(let path):
            return "Abacus binary does not exist at path: \(path)"
        case .binaryNotExecutable(let path):
            return "Abacus binary is not executable at path: \(path)"
        }
    }
}

/// Configuration for locating and validating the locally built `abacus` binary.
public struct AbacusConfiguration: Sendable, Equatable {
    /// Explicit absolute default path to the locally built `abacus` binary.
    public static let defaultBinaryPath = "/Volumes/CrucialX10/andrewbierman/Code/gascity-config/runtime/mac-fleet/rigs/abacus/worktrees/ab-b1trm/bin/abacus"

    /// Absolute path to the `abacus` executable.
    public let binaryPath: String

    /// Creates a configuration with the given binary path (defaults to `defaultBinaryPath`).
    public init(binaryPath: String = AbacusConfiguration.defaultBinaryPath) {
        self.binaryPath = binaryPath
    }

    /// Validates that `binaryPath` is non-empty, absolute, exists, and is executable.
    public func validate(fileManager: FileManager = .default) throws(ConfigurationError) {
        guard !binaryPath.isEmpty else {
            throw .emptyPath
        }
        guard (binaryPath as NSString).isAbsolutePath else {
            throw .relativePath(binaryPath)
        }
        guard fileManager.fileExists(atPath: binaryPath) else {
            throw .binaryNotFound(binaryPath)
        }
        guard fileManager.isExecutableFile(atPath: binaryPath) else {
            throw .binaryNotExecutable(binaryPath)
        }
    }

    /// Creates and immediately validates an `AbacusConfiguration`.
    public static func validated(
        binaryPath: String = AbacusConfiguration.defaultBinaryPath,
        fileManager: FileManager = .default
    ) throws(ConfigurationError) -> AbacusConfiguration {
        let configuration = AbacusConfiguration(binaryPath: binaryPath)
        try configuration.validate(fileManager: fileManager)
        return configuration
    }
}
