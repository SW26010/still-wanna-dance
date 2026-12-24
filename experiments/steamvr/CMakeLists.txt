cmake_minimum_required(VERSION 3.24)
project(SWDPanel LANGUAGES CXX C RC)
if(NOT MSVC OR NOT CMAKE_SIZEOF_VOID_P EQUAL 8)
    message(FATAL_ERROR "Use MSVC x64")
endif()

# Verify archives before extraction. Separate unpacked trees by digest so updates
# never inherit removed SDK files. The OpenVR project writes its .lib into its tree.
set(cache_dir "${CMAKE_CURRENT_SOURCE_DIR}/../../artifacts/steamvr-deps")
function(sdk name archive url digest)
    file(MAKE_DIRECTORY "${cache_dir}")
    set(path "${cache_dir}/${archive}")
    if(NOT EXISTS "${path}")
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

set(vr 2.18.4)
set(web 1.0.3650.58)
sdk(vr_dir "openvr-${vr}.tar.gz"
    "https://codeload.github.com/ValveSoftware/openvr/tar.gz/refs/tags/v${vr}"
    1c26aedd0f65f70e654cbf8bc6cee1cec7d9047c240ae8cb0bb86ac7f0bc4462
    "openvr-${vr}/CMakeLists.txt" "openvr-${vr}/src/*" "openvr-${vr}/headers/*" "openvr-${vr}/LICENSE")
sdk(web_dir "webview2-${web}.nupkg"
    "https://api.nuget.org/v3-flatcontainer/microsoft.web.webview2/${web}/microsoft.web.webview2.${web}.nupkg"
    911a472128c82ac8baa0c486c23342cc9dd6e7dc50d754e676726642ca065c60
    "build/native/include/*" "build/native/x64/WebView2LoaderStatic.lib" "LICENSE.txt" "NOTICE.txt")

set(openvr "${vr_dir}/openvr-${vr}")
set(CMAKE_POLICY_DEFAULT_CMP0091 NEW)
set(CMAKE_MSVC_RUNTIME_LIBRARY MultiThreaded)
set(BUILD_SHARED OFF CACHE BOOL "Build OpenVR as a static library" FORCE)
add_subdirectory("${openvr}" openvr-build EXCLUDE_FROM_ALL)
get_target_property(kind openvr_api64 TYPE)
if(NOT kind STREQUAL "STATIC_LIBRARY")
    message(FATAL_ERROR "Expected static OpenVR")
endif()

add_executable(SWD-VR WIN32 panel.cpp panel.rc)
target_compile_features(SWD-VR PRIVATE cxx_std_20)
target_compile_definitions(SWD-VR PRIVATE OPENVR_BUILD_STATIC)
target_compile_options(SWD-VR PRIVATE $<$<COMPILE_LANGUAGE:CXX>:/utf-8>)
target_link_options(SWD-VR PRIVATE /ENTRY:mainCRTStartup)
target_include_directories(SWD-VR PRIVATE "${CMAKE_CURRENT_SOURCE_DIR}" "${web_dir}/build/native/include")
target_link_libraries(SWD-VR PRIVATE openvr_api64 "${web_dir}/build/native/x64/WebView2LoaderStatic.lib"
    windowsapp d3d11 user32 gdi32 ole32 shell32 CoreMessaging shlwapi version advapi32)
# Localized MSVC /showIncludes output can leave Ninja with an empty dependency list.
set_property(SOURCE panel.cpp PROPERTY OBJECT_DEPENDS "${CMAKE_CURRENT_SOURCE_DIR}/overlay.h")
set_property(SOURCE panel.rc PROPERTY OBJECT_DEPENDS
    "${CMAKE_CURRENT_SOURCE_DIR}/panel.js;${CMAKE_CURRENT_SOURCE_DIR}/../../internal/branding/logo.ico")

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
foreach(doc LICENSE NOTICE)
    install(FILES "${web_dir}/${doc}.txt" DESTINATION licenses RENAME WebView2-${doc}.txt)
endforeach()
