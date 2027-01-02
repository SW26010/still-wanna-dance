cmake_minimum_required(VERSION 3.24)
project(SWDPanel LANGUAGES CXX C RC)
if(NOT MSVC OR NOT CMAKE_SIZEOF_VOID_P EQUAL 8)
    message(FATAL_ERROR "Use MSVC x64")
endif()

# Verify archives before extraction. Separate unpacked trees by digest so updates
# never inherit removed SDK files. The OpenVR project writes its .lib into its tree.
set(cache_dir "${CMAKE_CURRENT_SOURCE_DIR}/../../artifacts/steamvr-deps")
file(READ "${CMAKE_CURRENT_SOURCE_DIR}/sdk.json" sdk_manifest)
if(DEFINED ENV{SWD_PANEL_SDK_DIR})
    file(TO_CMAKE_PATH "$ENV{SWD_PANEL_SDK_DIR}" cache_dir)
endif()
function(sdk name component)
    string(JSON archive GET "${sdk_manifest}" ${component} file)
    string(JSON url GET "${sdk_manifest}" ${component} url)
    string(JSON digest GET "${sdk_manifest}" ${component} sha256)
    file(MAKE_DIRECTORY "${cache_dir}")
    set(path "${cache_dir}/${archive}")
    if(NOT EXISTS "${path}")
        if(DEFINED ENV{SWD_PANEL_SDK_DIR})
            message(FATAL_ERROR "Missing offline SDK archive: ${path}")
        endif()
        message(STATUS "Downloading ${archive}")
        file(DOWNLOAD "${url}" "${path}.part" EXPECTED_HASH SHA256=${digest} TLS_VERIFY ON TIMEOUT 600)
        file(RENAME "${path}.part" "${path}")
    endif()
    file(SHA256 "${path}" actual)
    if(NOT actual STREQUAL digest)
        message(FATAL_ERROR "SHA256 mismatch: ${path}. Remove the invalid cache file and retry.")
    endif()
    string(SUBSTRING "${digest}" 0 12 key)
    set(dir "${CMAKE_CURRENT_BINARY_DIR}/sdk/${key}")
    if(NOT EXISTS "${dir}/.ready")
        file(ARCHIVE_EXTRACT INPUT "${path}" DESTINATION "${dir}" PATTERNS ${ARGN})
        file(TOUCH "${dir}/.ready")
    endif()
    set(${name} "${dir}" PARENT_SCOPE)
endfunction()

string(JSON vr_root GET "${sdk_manifest}" openvr root)
sdk(vr_dir openvr
    "${vr_root}/CMakeLists.txt" "${vr_root}/src/*" "${vr_root}/headers/*" "${vr_root}/LICENSE")
sdk(web_dir webview2 "build/native/include/*" "LICENSE.txt" "NOTICE.txt")

string(JSON loader_root GET "${sdk_manifest}" loader root)
sdk(loader_dir loader "${loader_root}/Source/*" "${loader_root}/LICENSE.md")
set(loader "${loader_dir}/${loader_root}")
# Upstream includes ../Include/WebView2.h. Compile both translation units against the panel's SDK.
configure_file("${web_dir}/build/native/include/WebView2.h" "${loader}/Include/WebView2.h" COPYONLY)

set(openvr "${vr_dir}/${vr_root}")
set(CMAKE_POLICY_DEFAULT_CMP0091 NEW)
set(CMAKE_MSVC_RUNTIME_LIBRARY MultiThreaded)
set(BUILD_SHARED OFF CACHE BOOL "Build OpenVR as a static library" FORCE)
add_subdirectory("${openvr}" openvr-build EXCLUDE_FROM_ALL)
get_target_property(kind openvr_api64 TYPE)
if(NOT kind STREQUAL "STATIC_LIBRARY")
    message(FATAL_ERROR "Expected static OpenVR")
endif()

add_executable(SWD-VR WIN32 panel.cpp panel.rc "${loader}/Source/WebView2Loader.cpp")
target_compile_features(SWD-VR PRIVATE cxx_std_20)
target_compile_definitions(SWD-VR PRIVATE OPENVR_BUILD_STATIC)
target_compile_options(SWD-VR PRIVATE $<$<COMPILE_LANGUAGE:CXX>:/utf-8>)
target_link_options(SWD-VR PRIVATE /ENTRY:mainCRTStartup)
target_include_directories(SWD-VR PRIVATE "${CMAKE_CURRENT_SOURCE_DIR}" "${web_dir}/build/native/include")
target_link_libraries(SWD-VR PRIVATE openvr_api64
    windowsapp d3d11 dxgi user32 gdi32 ole32 shell32 CoreMessaging shlwapi version advapi32)
# Localized MSVC /showIncludes output can leave Ninja with an empty dependency list.
set_property(SOURCE panel.cpp PROPERTY OBJECT_DEPENDS "${CMAKE_CURRENT_SOURCE_DIR}/overlay.h")
set_property(SOURCE panel.rc PROPERTY OBJECT_DEPENDS
    "${CMAKE_CURRENT_SOURCE_DIR}/panel.js;${CMAKE_CURRENT_SOURCE_DIR}/../../internal/branding/logo.ico")

# Exercise the real panel against an isolated OpenVR runtime. Never install the fixture.
add_library(init-runtime SHARED EXCLUDE_FROM_ALL test-init.cpp)
target_include_directories(init-runtime PRIVATE "${openvr}/headers" "${openvr}/src")
set_target_properties(init-runtime PROPERTIES OUTPUT_NAME vrclient_x64
    RUNTIME_OUTPUT_DIRECTORY "${CMAKE_CURRENT_BINARY_DIR}/test-init/bin")
add_custom_target(test-init
    COMMAND node "${CMAKE_CURRENT_SOURCE_DIR}/test-init.cjs" "$<TARGET_FILE:SWD-VR>" "$<TARGET_FILE_DIR:init-runtime>/.."
    DEPENDS SWD-VR init-runtime VERBATIM)

# Interactive, opt-in test using the installed SteamVR compositor and its null driver.
add_executable(test-mirror EXCLUDE_FROM_ALL test-mirror.cpp)
target_compile_features(test-mirror PRIVATE cxx_std_17)
target_compile_definitions(test-mirror PRIVATE OPENVR_BUILD_STATIC NOMINMAX)
target_link_libraries(test-mirror PRIVATE openvr_api64 d3d11 dxgi gdiplus)
add_custom_target(test-virtual-headset
    COMMAND pwsh -NoProfile -File "${CMAKE_CURRENT_SOURCE_DIR}/test-virtual-headset.ps1"
        "$<TARGET_FILE:SWD-VR>" "$<TARGET_FILE:test-mirror>"
    WORKING_DIRECTORY "${CMAKE_CURRENT_SOURCE_DIR}/../.."
    DEPENDS SWD-VR test-mirror USES_TERMINAL VERBATIM)

# Keep the license embedded in Valve's amalgamated JsonCpp source in sync.
file(READ "${openvr}/src/jsoncpp.cpp" jsoncpp LIMIT 8192)
string(FIND "${jsoncpp}" "// End of content of file: LICENSE" end)
if(end LESS 1)
    message(FATAL_ERROR "Review the updated JsonCpp license block")
endif()
string(SUBSTRING "${jsoncpp}" 0 ${end} notice)
file(WRITE "${CMAKE_CURRENT_BINARY_DIR}/JsonCpp-LICENSE.txt" "${notice}")
install(TARGETS SWD-VR RUNTIME DESTINATION runtime/steamvr)
install(FILES "${openvr}/LICENSE" DESTINATION licenses RENAME openvr-license.txt)
install(FILES "${CMAKE_CURRENT_BINARY_DIR}/JsonCpp-LICENSE.txt" DESTINATION licenses)
install(FILES "${loader}/LICENSE.md" DESTINATION licenses RENAME OpenWebView2Loader-LICENSE.md)
foreach(doc LICENSE NOTICE)
    install(FILES "${web_dir}/${doc}.txt" DESTINATION licenses RENAME WebView2-${doc}.txt)
endforeach()
