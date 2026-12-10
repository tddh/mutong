/* 运行时模板编译器显式注册。
   生产构建里 vue 可能被 resolve 成 runtime-only（vite alias 未生效时），
   in-DOM / 字符串模板的页面 mount 会静默 no-op，留下 {{ }} 原文。
   所有含字符串模板或 in-DOM 模板的入口都必须 import 本模块一次。
   幂等：测试环境 alias 已指向全量构建（自带编译器），重复 register 会
   引入第二份 runtime 实例导致 render.call 失效，故已注册则跳过。 */
import * as Vue from 'vue'
import { compile } from '@vue/compiler-dom'

if (!Vue.compile) Vue.registerRuntimeCompiler(compile)