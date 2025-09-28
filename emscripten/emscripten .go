package emscripten

import (
	"context"
	"fmt"
	"math"
	"os"
	"sync"

	"github.com/tetratelabs/wazero"
	"github.com/tetratelabs/wazero/api"
)

func DefineEnvModule(ctx context.Context, r wazero.Runtime) error {
	envBuilder := r.NewHostModuleBuilder("env")

	asmBuilder := r.NewHostModuleBuilder("asm2wasm")
	asmBuilder.NewFunctionBuilder().
		WithFunc(func(ctx context.Context, m api.Module, a, b float64) float64 {
			return math.Mod(a, b)
		}).
		Export("f64-rem")
	asmBuilder.NewFunctionBuilder().
		WithFunc(func(ctx context.Context, m api.Module, a, b int32) int32 {
			return a % b
		}).
		Export("i32-rem-s")
	asmBuilder.Instantiate(ctx)

	// 1. 实例化 global 模块
	globalBuilder := r.NewHostModuleBuilder("global")
	globalBuilder.NewFunctionBuilder().
		WithFunc(func(ctx context.Context, m api.Module) float64 {
			return math.NaN()
		}).
		Export("NaN")
	globalBuilder.NewFunctionBuilder().
		WithFunc(func(ctx context.Context, m api.Module) float64 {
			return math.Inf(1)
		}).
		Export("Infinity")
	globalBuilder.Instantiate(ctx)

	// 必需函数：abort
	envBuilder.NewFunctionBuilder().
		WithFunc(func(ctx context.Context, m api.Module, code int32) {
			fmt.Println("WASM abort called")
			os.Exit(1)
		}).
		Export("abort")
	envBuilder.NewFunctionBuilder().
		WithFunc(func(ctx context.Context, m api.Module, size uint32) uint32 {
			fmt.Printf("⚡ ___cxa_allocate_exception(%d bytes)\n", size)
			return 2 * 1024 * 1024
		}).
		Export("___cxa_allocate_exception")
	envBuilder.NewFunctionBuilder().
		WithFunc(func(ctx context.Context, m api.Module, ptr, typePtr, destructor uint32) {
			fmt.Printf("⚡ ___cxa_throw(ptr=%d, type=%d, dtor=%d)\n", ptr, typePtr, destructor)
			// 在真实环境中这里会实际抛出异常
			fmt.Println("💥 C++ exception thrown!")
		}).
		Export("___cxa_throw")
	envBuilder.NewFunctionBuilder().
		WithFunc(func(ctx context.Context, m api.Module, lockPtr uint32) {}).
		Export("___lock")
	envBuilder.NewFunctionBuilder().
		WithFunc(func(ctx context.Context, m api.Module, lockPtr uint32) {}).
		Export("___unlock")
	envBuilder.NewFunctionBuilder().
		WithFunc(func(ctx context.Context, m api.Module, pathPtr, pathLen uint32) uint32 {
			fmt.Printf("🗂️ ___map_file(path=%d, len=%d, flags=%d)\n", pathPtr, pathLen)
			// 返回文件描述符或错误代码
			return 0 // 成功
		}).
		Export("___map_file")

	envBuilder.NewFunctionBuilder().
		WithFunc(func(ctx context.Context, m api.Module, code int32) {
			// ___buildEnvironment - Emscripten 环境构建函数
			fmt.Println("___buildEnvironment called")
		}).
		Export("___buildEnvironment")
	envBuilder.NewFunctionBuilder().
		WithFunc(func(ctx context.Context, m api.Module, fd uint32) int32 {
			return 0
		}).
		Export("___wasi_fd_close")

	envBuilder.NewFunctionBuilder().
		WithFunc(func(ctx context.Context, m api.Module, fd, iovsPtr, iovsLen, nreadPtr uint32) int32 {
			return 0
		}).
		Export("___wasi_fd_read")

	envBuilder.NewFunctionBuilder().
		WithFunc(func(ctx context.Context, m api.Module, fd, iovsPtr, iovsLen, nwrittenPtr uint32) int32 {
			return 0
		}).
		Export("___wasi_fd_write")

	envBuilder.NewFunctionBuilder().
		WithFunc(func(ctx context.Context, m api.Module, fd, offsetPtr, whence, newOffsetPtr uint32) int32 {
			return 0
		}).
		Export("___wasi_fd_seek")
	envBuilder.NewFunctionBuilder().
		WithFunc(func(ctx context.Context, m api.Module, xx int32) {
			// 空实现 - 只是为了让模块加载
		}).
		Export("__embind_finalize_value_array")
	envBuilder.NewFunctionBuilder().
		WithFunc(func(ctx context.Context, m api.Module, typeId, namePtr, size, x, x1 uint32) {
			// __embind_register_bool: 注册 bool 类型
		}).
		Export("__embind_register_bool")

	envBuilder.NewFunctionBuilder().
		WithFunc(func(ctx context.Context, m api.Module, xx int32) {
			// 空实现
		}).
		Export("__embind_finalize_value_object")

		// 自动注册所有可能的系统调用（0-300）
	for i := 0; i <= 300; i++ {
		registerSystemCall(envBuilder, i)
	}

	// 必需函数：_emscripten_memcpy_big
	envBuilder.NewFunctionBuilder().
		WithFunc(func(ctx context.Context, m api.Module, dest, src, size uint32) uint32 {
			mem := m.Memory()
			if mem == nil {
				return 0
			}
			data, ok := mem.Read(src, size)
			if !ok {
				return 0
			}
			mem.Write(dest, data)
			return dest
		}).
		Export("_emscripten_memcpy_big")

	// 内存管理函数
	envBuilder.NewFunctionBuilder().
		WithFunc(func(ctx context.Context, m api.Module, size uint32) uint32 {
			// 简单的内存分配
			return 1024 * 1024 // 返回固定地址
		}).
		Export("malloc")
	envBuilder.NewFunctionBuilder().
		WithFunc(func(ctx context.Context, m api.Module,
			classType, namePtr, constructorSig, destructorSig, x, x1, x2, x3, x4, x5, x6, x7, x8 uint32) {

			// 从内存中读取类名
			className := readNullTerminatedString(m.Memory(), namePtr)
			constrSig := readNullTerminatedString(m.Memory(), constructorSig)
			destrSig := readNullTerminatedString(m.Memory(), destructorSig)

			fmt.Printf("🔧 Registering class: %s (ctor: %s, dtor: %s)\n",
				className, constrSig, destrSig)

			// 创建类信息
			classInfo := &ClassInfo{
				Name:           className,
				ConstructorSig: constrSig,
				DestructorSig:  destrSig,
				Methods:        make(map[string]*MethodInfo),
				Properties:     make(map[string]*PropertyInfo),
			}

			// 存储到注册表
			classMutex.Lock()
			classRegistry[classType] = classInfo
			classMutex.Unlock()

		}).
		Export("__embind_register_class")
	envBuilder.NewFunctionBuilder().
		WithFunc(func(ctx context.Context, m api.Module, classType, methodNamePtr, signature, funcPtr, x, x1, x2 uint32) {
			// 注册类静态方法
		}).
		Export("__embind_register_class_class_function")

	envBuilder.NewFunctionBuilder().
		WithFunc(func(ctx context.Context, m api.Module,
			classType, methodNamePtr, signature, funcPtr, x, x1 uint32) {

			methodName := readNullTerminatedString(m.Memory(), methodNamePtr)
			sig := readNullTerminatedString(m.Memory(), signature)

			classMutex.RLock()
			if classInfo, exists := classRegistry[classType]; exists {
				classInfo.Methods[methodName] = &MethodInfo{
					Signature: sig,
					FuncPtr:   funcPtr,
				}
				fmt.Printf("  Registered constructor: %s.%s (%s)\n",
					classInfo.Name, methodName, sig)
			}
			classMutex.RUnlock()

		}).
		Export("__embind_register_class_constructor")

	envBuilder.NewFunctionBuilder().
		WithFunc(func(ctx context.Context, m api.Module, classType, methodNamePtr, signature, funcPtr, x, x1, x2, x3 uint32) {
		}).
		Export("__embind_register_class_function")

	envBuilder.NewFunctionBuilder().
		WithFunc(func(ctx context.Context, m api.Module, classType, fieldNamePtr, getterSig, setterSig, getterPtr, setterPtr, offset, x, x1, x2 uint32) {
		}).
		Export("__embind_register_class_property")

	// 5. 常量和函数注册
	envBuilder.NewFunctionBuilder().
		WithFunc(func(ctx context.Context, m api.Module, namePtr, value uint32, xx float64) {}).
		Export("__embind_register_constant")

	envBuilder.NewFunctionBuilder().
		WithFunc(func(ctx context.Context, m api.Module, namePtr, signature, funcPtr, x, x1, x2 uint32) {}).
		Export("__embind_register_function")

	envBuilder.NewFunctionBuilder().
		WithFunc(func(ctx context.Context, m api.Module, typeId, namePtr uint32) {}).
		Export("__embind_register_emval")

	envBuilder.NewFunctionBuilder().
		WithFunc(func(ctx context.Context, m api.Module, handle uint32) {}).
		Export("__emval_decref")

	envBuilder.NewFunctionBuilder().
		WithFunc(func(ctx context.Context, m api.Module, handle uint32) {}).
		Export("__emval_incref")

	envBuilder.NewFunctionBuilder().
		WithFunc(func(ctx context.Context, m api.Module, handle, propertyNamePtr uint32) uint32 {
			return 0
		}).
		Export("__emval_get_property")

	envBuilder.NewFunctionBuilder().
		WithFunc(func(ctx context.Context, m api.Module, ptr uint32) {
			// 内存释放 - 简单实现
		}).
		Export("free")

	// 其他必需的 Emscripten 函数
	envBuilder.NewFunctionBuilder().
		WithFunc(func(ctx context.Context, m api.Module) float64 {
			// 模拟 performance.now()
			return 0
		}).
		Export("emscripten_get_now")

	envBuilder.NewFunctionBuilder().
		WithFunc(func(ctx context.Context, m api.Module, typeId, namePtr, size uint32) {
			// 注册 float 类型
		}).
		Export("__embind_register_float")

	envBuilder.NewFunctionBuilder().
		WithFunc(func(ctx context.Context, m api.Module, typeId, namePtr, size, signed, x uint32) {
			// 注册整数类型
		}).
		Export("__embind_register_integer")
		// 6. 智能指针
	envBuilder.NewFunctionBuilder().
		WithFunc(func(ctx context.Context, m api.Module, pointerType, rawPointerType, namePtr, smartPtrConstructor, smartPtrDestructor, rawPointerGetter, x, x1, x2, x3, x4, x5 uint32) {
			// 注册智能指针类型
		}).
		Export("__embind_register_smart_ptr")
	envBuilder.NewFunctionBuilder().
		WithFunc(func(ctx context.Context, m api.Module, x, x1 uint32) {
			// 注册 void 类型
		}).
		Export("__embind_register_void")

	// 2. 字符串和内存视图
	envBuilder.NewFunctionBuilder().
		WithFunc(func(ctx context.Context, m api.Module, typeId, namePtr uint32) {
			// 注册 std::string 类型
		}).
		Export("__embind_register_std_string")

	envBuilder.NewFunctionBuilder().
		WithFunc(func(ctx context.Context, m api.Module, typeId, namePtr, size uint32) {
			// 注册内存视图类型
		}).
		Export("__embind_register_memory_view")

	envBuilder.NewFunctionBuilder().
		WithFunc(func(ctx context.Context, m api.Module, typeId, namePtr, x uint32) {
			// 注册宽字符串类型
		}).
		Export("__embind_register_std_wstring")

	envBuilder.NewFunctionBuilder().
		WithFunc(func(ctx context.Context, m api.Module, namePtr, fieldsPtr, x, x1, x2, x3 uint32) {
			// 注册值对象
		}).
		Export("__embind_register_value_object")

	envBuilder.NewFunctionBuilder().
		WithFunc(func(ctx context.Context, m api.Module, namePtr, elementType, x, x1, x2, x3 uint32) {}).
		Export("__embind_register_value_array")

	envBuilder.NewFunctionBuilder().
		WithFunc(func(ctx context.Context, m api.Module, arrayType, getterSig, setterSig, getterPtr, setterPtr, x, x1, x2, x3 uint32) {
		}).
		Export("__embind_register_value_array_element")

	envBuilder.NewFunctionBuilder().
		WithFunc(func(ctx context.Context, m api.Module, objectType, fieldNamePtr, getterSig, setterSig, getterPtr, setterPtr, x, x1, x2, x3 uint32) {
		}).
		Export("__embind_register_value_object_field")

	envBuilder.NewFunctionBuilder().
		WithFunc(func(ctx context.Context, m api.Module, code uint32) {
			fmt.Printf("WASM exit called with code: %d\n", code)
			os.Exit(int(code))
		}).
		Export("exit")

	envBuilder.NewFunctionBuilder().
		WithFunc(func(ctx context.Context, m api.Module, valueType, value uint32) uint32 {
			// 获取值
			return 0
		}).
		Export("__emval_take_value")

	envBuilder.NewFunctionBuilder().
		WithFunc(func(ctx context.Context, m api.Module, handle, valueType, x uint32) float64 {
			// 类型转换
			return 0
		}).
		Export("__emval_as")
	envBuilder.NewFunctionBuilder().
		WithFunc(func(ctx context.Context, m api.Module, handle, methodNamePtr, argsPtr, argsCount uint32) uint32 {
			return 0
		}).
		Export("__emval_call_void_method")

	envBuilder.NewFunctionBuilder().
		WithFunc(func(ctx context.Context, m api.Module, handle, methodNamePtr uint32) uint32 {
			return 0
		}).
		Export("__emval_get_method_caller")

	envBuilder.NewFunctionBuilder().
		WithFunc(func(ctx context.Context, m api.Module, valueType, value uint32) uint32 {
			return 0
		}).
		Export("__emval_take_value")

	envBuilder.NewFunctionBuilder().
		WithFunc(func(ctx context.Context, m api.Module, elementsPtr, count uint32) uint32 {
			// 创建新数组
			return 0
		}).
		Export("__emval_new_array")

	envBuilder.NewFunctionBuilder().
		WithFunc(func(ctx context.Context, m api.Module, strPtr uint32) uint32 {
			// 创建 C 字符串
			return 0
		}).
		Export("__emval_new_cstring")

	envBuilder.NewFunctionBuilder().
		WithFunc(func(ctx context.Context, m api.Module) {
			// 运行析构函数
		}).
		Export("__emval_run_destructors")

	envBuilder.NewFunctionBuilder().
		WithFunc(func(ctx context.Context, m api.Module, ptr uint32) {
			// 打印字符串
			mem := m.Memory()
			if mem != nil {
				str := readString(mem, ptr)
				fmt.Printf("WASM: %s\n", str)
			}
		}).
		Export("puts")

	// 数学函数
	envBuilder.NewFunctionBuilder().
		WithFunc(func(ctx context.Context, m api.Module, x float64) float64 {
			return x
		}).
		Export("sin")

	envBuilder.NewFunctionBuilder().
		WithFunc(func(ctx context.Context, m api.Module, x float64) float64 {
			return x
		}).
		Export("cos")

	envBuilder.NewFunctionBuilder().
		WithFunc(func(ctx context.Context, m api.Module, x float64) float64 {
			return x
		}).
		Export("sqrt")

	// 实例化 env 模块
	_, err := envBuilder.Instantiate(ctx)
	return err
}

func registerSystemCall(builder wazero.HostModuleBuilder, callNum int) {
	// 根据系统调用号确定参数数量
	switch callNum {
	case 0:
		// ___syscall0 - 无参数
		builder.NewFunctionBuilder().
			WithFunc(func(ctx context.Context, m api.Module) int32 {
				return 0
			}).
			Export("___syscall0")

	case 1:
		// ___syscall1 - 1个参数
		builder.NewFunctionBuilder().
			WithFunc(func(ctx context.Context, m api.Module, a1 uint32) int32 {
				return 0
			}).
			Export("___syscall1")

	case 2:
		// ___syscall2 - 2个参数
		builder.NewFunctionBuilder().
			WithFunc(func(ctx context.Context, m api.Module, a1, a2 uint32) int32 {
				return 0
			}).
			Export("___syscall2")
	case 221:
		// ___syscall2 - 2个参数
		builder.NewFunctionBuilder().
			WithFunc(func(ctx context.Context, m api.Module, a1, a2 uint32) int32 {
				return 0
			}).
			Export("___syscall221")

	default:
		// 大多数系统调用使用3个参数
		builder.NewFunctionBuilder().
			WithFunc(func(ctx context.Context, m api.Module, a1, a2 uint32) int32 {
				return 0
			}).
			Export(fmt.Sprintf("___syscall%d", callNum))
	}
}

// 读取以null结尾的字符串
func readString(mem api.Memory, ptr uint32) string {
	var data []byte
	for i := ptr; ; i++ {
		b, ok := mem.Read(i, 1)
		if !ok || b[0] == 0 {
			break
		}
		data = append(data, b[0])
	}
	return string(data)
}

// 辅助函数：从内存读取以null结尾的字符串
func readNullTerminatedString(mem api.Memory, ptr uint32) string {
	if mem == nil {
		return ""
	}

	var data []byte
	for i := ptr; ; i++ {
		b, ok := mem.Read(i, 1)
		if !ok || b[0] == 0 {
			break
		}
		data = append(data, b[0])
	}
	return string(data)
}

// 完整的 Embind 初始化函数
func registerAllEmbindFunctions(builder wazero.HostModuleBuilder) {
	registerEmbindFunctions(builder)

	// 其他相关的 Embind 函数
	builder.NewFunctionBuilder().
		WithFunc(func(ctx context.Context, m api.Module) {
			fmt.Println("🎯 Embind system initialized")
		}).
		Export("init_embind")

	builder.NewFunctionBuilder().
		WithFunc(func(ctx context.Context, m api.Module) {
			fmt.Println("🎯 Emval system initialized")
		}).
		Export("init_emval")

	builder.NewFunctionBuilder().
		WithFunc(func(ctx context.Context, m api.Module) {
			fmt.Println("🎯 ClassHandle system initialized")
		}).
		Export("init_ClassHandle")

	builder.NewFunctionBuilder().
		WithFunc(func(ctx context.Context, m api.Module) {
			fmt.Println("🎯 RegisteredPointer system initialized")
		}).
		Export("init_RegisteredPointer")
}
func registerEmbindFunctions(builder wazero.HostModuleBuilder) {
	// Embind 是 Emscripten 的 C++ 绑定系统
	// 这里只提供空实现，因为通常不需要实际功能

	embindFunctions := []string{
		"__embind_finalize_value_array",
		"__embind_finalize_value_object",
		"__embind_register_bool",
		"__embind_register_class",
		"__embind_register_class_class_function",
		"__embind_register_class_constructor",
		"__embind_register_class_function",
		"__embind_register_class_property",
		"__embind_register_constant",
		"__embind_register_emval",
		"__embind_register_float",
		"__embind_register_function",
		"__embind_register_integer",
		"__embind_register_memory_view",
		"__embind_register_smart_ptr",
		"__embind_register_std_string",
		"__embind_register_std_wstring",
		"__embind_register_value_array",
		"__embind_register_value_array_element",
		"__embind_register_value_object",
		"__embind_register_value_object_field",
		"__embind_register_void",
		"__emval_as",
		"__emval_call_void_method",
		"__emval_decref",
		"__emval_get_method_caller",
		"__emval_get_property",
		"__emval_incref",
		"__emval_new_array",
		"__emval_new_cstring",
		"__emval_run_destructors",
		"__emval_set_property",
		"__emval_take_value",
		"_abort",
		"_llvm_exp2_f32",
		"_llvm_exp2_f64",
		"_llvm_log10_f64",
		"_llvm_stackrestore",
		"_llvm_stacksave",
		"_llvm_trap",
		"_pthread_mutexattr_destroy",
		"_pthread_mutexattr_init",
		"_pthread_mutexattr_settype",
		"_sched_yield",
		"_strftime_l",
		"_sysconf",
	}

	for _, funcName := range embindFunctions {
		builder.NewFunctionBuilder().
			WithFunc(func(ctx context.Context, m api.Module, args ...uint32) uint32 {
				return 0
			}).
			Export(funcName)
	}
}

var (
	classRegistry = make(map[uint32]*ClassInfo)
	classMutex    sync.RWMutex
	nextClassID   uint32 = 1
)

type ClassInfo struct {
	Name           string
	ConstructorSig string
	DestructorSig  string
	Methods        map[string]*MethodInfo
	Properties     map[string]*PropertyInfo
}

type MethodInfo struct {
	Signature string
	FuncPtr   uint32
}

type PropertyInfo struct {
	GetterSig string
	SetterSig string
	GetterPtr uint32
	SetterPtr uint32
	Offset    uint32
}
