package main

import (
	"context"
	"fmt"
	"os"

	"github.com/dosgo/wasmTest/emscripten"
	"github.com/tetratelabs/wazero"
	"github.com/tetratelabs/wazero/imports/wasi_snapshot_preview1"
)

func main() {
	ctx := context.Background()
	r := wazero.NewRuntime(ctx)
	defer r.Close(ctx)

	fmt.Println("Initializing OpenCV-WASM...")

	// 1. 实例化 WASI
	if _, err := wasi_snapshot_preview1.Instantiate(ctx, r); err != nil {
		fmt.Printf("Failed to instantiate WASI: %v\n", err)
		os.Exit(1)
	}

	// 2. 实例化 env 模块
	if err := emscripten.DefineEnvModule(ctx, r); err != nil {
		fmt.Printf("Failed to instantiate env module: %v\n", err)
		os.Exit(1)
	}

	// 3. 加载 WASM 文件
	wasmFile := "opencv.wasm"
	if _, err := os.Stat(wasmFile); os.IsNotExist(err) {
		fmt.Printf("WASM file '%s' not found\n", wasmFile)
		fmt.Println("Download it with:")
		fmt.Println("wget https://cdn.jsdelivr.net/npm/opencv-wasm@4.3.0-10/opencv.wasm")
		os.Exit(1)
	}

	wasmBytes, err := os.ReadFile(wasmFile)
	if err != nil {
		fmt.Printf("Failed to read wasm file: %v\n", err)
		os.Exit(1)
	}

	fmt.Printf("Loaded WASM file: %d bytes\n", len(wasmBytes))

	// 4. 实例化模块
	mod, err := r.Instantiate(ctx, wasmBytes)
	if err != nil {
		fmt.Printf("Failed to instantiate module: %v\n", err)
		os.Exit(1)
	}

	fmt.Println("✅ OpenCV-WASM module instantiated successfully!")

	// 5. 列出导出函数
	fmt.Println("\nExported functions:")

	//for name := range mod.ExportedFunctions() {
	//	fmt.Printf("  - %s\n", name)
	//}

	// 6. 检查内存
	if mem := mod.Memory(); mem != nil {
		fmt.Printf("\nMemory size: %d pages (%d MB)\n",
			mem.Size(), mem.Size()*64/1024)
	}

	// 7. 尝试调用一个简单的函数
	fmt.Println("\nTesting function calls...")
	if fn := mod.ExportedFunction("main"); fn != nil {
		fmt.Println("Found main function")
	}

	fmt.Println("\n🚀 OpenCV-WASM is ready to use!")
}
