function(fastdb_test name source library labels)
    add_executable(${name} ${source})
    target_link_libraries(${name} PRIVATE ${library} fastdb_build_flags)
    add_test(NAME ${name} COMMAND ${name})
    set_tests_properties(${name} PROPERTIES TIMEOUT 30 LABELS "${labels}")
endfunction()

fastdb_test(fastdb_memory native/memory.c fastdb_shared integration)
fastdb_test(fastdb_internal native/internal.c fastdb_static unit)
target_include_directories(fastdb_internal PRIVATE "${PROJECT_SOURCE_DIR}/src/core"
    "${PROJECT_SOURCE_DIR}/src/storage")
fastdb_test(fastdb_concurrency native/concurrency.c fastdb_static "integration;concurrency")
target_include_directories(fastdb_concurrency PRIVATE "${PROJECT_SOURCE_DIR}/src/core")

if(CMAKE_SYSTEM_NAME STREQUAL "Linux")
    fastdb_test(fastdb_alloc_failure native/alloc_failure.c fastdb_static "unit;fault")
    target_link_options(fastdb_alloc_failure PRIVATE -Wl,--wrap=malloc,--wrap=calloc)
    fastdb_test(fastdb_filesystem native/fs.c fastdb_static "integration;fault")
    target_include_directories(fastdb_filesystem PRIVATE "${PROJECT_SOURCE_DIR}/src/storage")
    fastdb_test(fastdb_wal native/wal.c fastdb_static "integration;fault;recovery")
    target_include_directories(fastdb_wal PRIVATE "${PROJECT_SOURCE_DIR}/src/core"
        "${PROJECT_SOURCE_DIR}/src/storage")
    fastdb_test(fastdb_manifest native/manifest.c fastdb_static "integration;fault;recovery")
    target_include_directories(fastdb_manifest PRIVATE "${PROJECT_SOURCE_DIR}/src/core"
        "${PROJECT_SOURCE_DIR}/src/storage")
    fastdb_test(fastdb_wal_set native/wal_set.c fastdb_static "integration;fault;recovery")
    target_include_directories(fastdb_wal_set PRIVATE "${PROJECT_SOURCE_DIR}/src/core"
        "${PROJECT_SOURCE_DIR}/src/storage")
    fastdb_test(fastdb_sstable_writer native/sstable_writer.c fastdb_static "integration;fault")
    target_include_directories(fastdb_sstable_writer PRIVATE "${PROJECT_SOURCE_DIR}/src/core"
        "${PROJECT_SOURCE_DIR}/src/storage")
    fastdb_test(fastdb_sstable_reader native/sstable_reader.c fastdb_static "integration;fault;concurrency")
    target_include_directories(fastdb_sstable_reader PRIVATE "${PROJECT_SOURCE_DIR}/src/core"
        "${PROJECT_SOURCE_DIR}/src/storage")
    fastdb_test(fastdb_sstable_codec native/sstable_codec.c fastdb_static "integration;fault")
    target_include_directories(fastdb_sstable_codec PRIVATE "${PROJECT_SOURCE_DIR}/src/core"
        "${PROJECT_SOURCE_DIR}/src/storage")
    fastdb_test(fastdb_block_cache native/block_cache.c fastdb_static "unit;fault")
    target_include_directories(fastdb_block_cache PRIVATE "${PROJECT_SOURCE_DIR}/src/storage")
    target_link_options(fastdb_block_cache PRIVATE -Wl,--wrap=malloc)
    fastdb_test(fastdb_flush native/flush.c fastdb_static "integration;fault;recovery")
    target_include_directories(fastdb_flush PRIVATE "${PROJECT_SOURCE_DIR}/src/core"
        "${PROJECT_SOURCE_DIR}/src/storage")
    fastdb_test(fastdb_crash native/crash.c fastdb_static "integration;recovery")
    target_include_directories(fastdb_crash PRIVATE "${PROJECT_SOURCE_DIR}/src/core"
        "${PROJECT_SOURCE_DIR}/src/storage")
    fastdb_test(fastdb_lsm native/lsm.c fastdb_shared "integration;recovery")
    fastdb_test(fastdb_persistent_memory native/persistent_memory.c fastdb_shared
        "integration;recovery")
    fastdb_test(fastdb_profiles native/profiles.c fastdb_shared "integration;recovery")
    target_include_directories(fastdb_profiles PRIVATE "${PROJECT_SOURCE_DIR}/src/core"
        "${PROJECT_SOURCE_DIR}/src/storage")
    fastdb_test(fastdb_config native/config.c fastdb_shared "integration;recovery")
    find_package(Python3 QUIET COMPONENTS Interpreter)
    if(Python3_Interpreter_FOUND)
        execute_process(COMMAND "${Python3_EXECUTABLE}" -c "from jsonschema import Draft202012Validator"
            RESULT_VARIABLE fastdb_schema_validator OUTPUT_QUIET ERROR_QUIET)
        if(fastdb_schema_validator STREQUAL "0")
            add_test(NAME fastdb_config_schema COMMAND "${Python3_EXECUTABLE}"
                "${CMAKE_CURRENT_SOURCE_DIR}/config_schema.py"
                "${PROJECT_SOURCE_DIR}/configs/native.schema.json" $<TARGET_FILE:fastdb_config>)
            set_tests_properties(fastdb_config_schema PROPERTIES TIMEOUT 15 LABELS integration)
        endif()
    endif()
    fastdb_test(fastdb_storage_stats native/storage_stats.c fastdb_static "integration;fault;recovery")
    target_include_directories(fastdb_storage_stats PRIVATE "${PROJECT_SOURCE_DIR}/src/core"
        "${PROJECT_SOURCE_DIR}/src/storage")
    fastdb_test(fastdb_snapshot native/snapshot.c fastdb_shared "integration;concurrency;recovery")
    target_link_libraries(fastdb_snapshot PRIVATE Threads::Threads)
    fastdb_test(fastdb_ttl native/ttl.c fastdb_static "integration;recovery")
    fastdb_test(fastdb_eviction native/eviction.c fastdb_shared integration)
    target_link_options(fastdb_ttl PRIVATE -Wl,--wrap=fdb_read_time)
    target_include_directories(fastdb_ttl PRIVATE "${PROJECT_SOURCE_DIR}/src/core"
        "${PROJECT_SOURCE_DIR}/src/storage")
    fastdb_test(fastdb_differential native/differential.c fastdb_static "integration;recovery")
    target_link_options(fastdb_differential PRIVATE -Wl,--wrap=fdb_read_time)
    fastdb_test(fastdb_format_fuzz native/format_fuzz.c fastdb_static "integration;fuzz")
    target_include_directories(fastdb_format_fuzz PRIVATE "${PROJECT_SOURCE_DIR}/src/core"
        "${PROJECT_SOURCE_DIR}/src/storage")
    fastdb_test(fastdb_lsm_stress native/lsm_stress.c fastdb_static "integration;concurrency;recovery")
    fastdb_test(fastdb_lsm_fault native/lsm_fault.c fastdb_static "integration;fault;recovery")
    target_include_directories(fastdb_lsm_fault PRIVATE "${PROJECT_SOURCE_DIR}/src/core"
        "${PROJECT_SOURCE_DIR}/src/storage")
    fastdb_test(fastdb_public_crash native/public_crash.c fastdb_static "integration;recovery")
    target_include_directories(fastdb_public_crash PRIVATE "${PROJECT_SOURCE_DIR}/src/core"
        "${PROJECT_SOURCE_DIR}/src/storage")
    fastdb_test(fastdb_rotation_crash native/rotation_crash.c fastdb_static "integration;recovery;fault")
    target_include_directories(fastdb_rotation_crash PRIVATE "${PROJECT_SOURCE_DIR}/src/core"
        "${PROJECT_SOURCE_DIR}/src/storage")
    fastdb_test(fastdb_interval_sync native/interval_sync.c fastdb_static
        "integration;concurrency;recovery;fault")
    target_include_directories(fastdb_interval_sync PRIVATE "${PROJECT_SOURCE_DIR}/src/core"
        "${PROJECT_SOURCE_DIR}/src/storage")
    fastdb_test(fastdb_group_commit native/group_commit.c fastdb_static
        "integration;concurrency;recovery;fault")
    target_include_directories(fastdb_group_commit PRIVATE "${PROJECT_SOURCE_DIR}/src"
        "${PROJECT_SOURCE_DIR}/src/core"
        "${PROJECT_SOURCE_DIR}/src/storage")
    fastdb_test(fastdb_merge native/merge.c fastdb_static "integration;fault")
    target_include_directories(fastdb_merge PRIVATE "${PROJECT_SOURCE_DIR}/src/core"
        "${PROJECT_SOURCE_DIR}/src/storage")
    fastdb_test(fastdb_compaction_plan native/compaction_plan.c fastdb_static unit)
    target_include_directories(fastdb_compaction_plan PRIVATE "${PROJECT_SOURCE_DIR}/src/core"
        "${PROJECT_SOURCE_DIR}/src/storage")
    fastdb_test(fastdb_compaction native/compaction.c fastdb_static "integration;recovery")
    target_include_directories(fastdb_compaction PRIVATE "${PROJECT_SOURCE_DIR}/src/core"
        "${PROJECT_SOURCE_DIR}/src/storage")
    fastdb_test(fastdb_background_flush native/background_flush.c fastdb_static
        "integration;concurrency;recovery;fault")
    target_include_directories(fastdb_background_flush PRIVATE "${PROJECT_SOURCE_DIR}/src/core"
        "${PROJECT_SOURCE_DIR}/src/storage")
    fastdb_test(fastdb_read_view native/read_view.c fastdb_static "integration;concurrency")
    target_include_directories(fastdb_read_view PRIVATE "${PROJECT_SOURCE_DIR}/src/core"
        "${PROJECT_SOURCE_DIR}/src/storage")
endif()

add_test(NAME fastdb_cli COMMAND sh "${CMAKE_CURRENT_SOURCE_DIR}/cli.sh" $<TARGET_FILE:fastdb-cli>)
set_tests_properties(fastdb_cli PROPERTIES TIMEOUT 15 LABELS integration)
add_test(NAME fastdb_legacy_export COMMAND sh "${CMAKE_CURRENT_SOURCE_DIR}/legacy_export.sh"
    $<TARGET_FILE:fastdb-legacy-export> $<TARGET_FILE:fastdb-cli>)
set_tests_properties(fastdb_legacy_export PROPERTIES TIMEOUT 20 LABELS integration)
add_test(NAME fastdb_benchmark COMMAND sh "${CMAKE_CURRENT_SOURCE_DIR}/benchmark.sh" $<TARGET_FILE:fastdb-bench>)
set_tests_properties(fastdb_benchmark PROPERTIES TIMEOUT 30 LABELS "integration;concurrency;benchmark")

# Test the relocatable distribution SDK using an uninstrumented consumer.
if(CMAKE_SYSTEM_NAME STREQUAL "Linux" AND FASTDB_SANITIZER STREQUAL "none"
        AND NOT IS_ABSOLUTE "${fastdb_package_dir}" AND NOT IS_ABSOLUTE "${CMAKE_INSTALL_INCLUDEDIR}")
    add_test(NAME fastdb_installed_package COMMAND sh "${CMAKE_CURRENT_SOURCE_DIR}/installed_package.sh"
        "${CMAKE_COMMAND}" "${PROJECT_BINARY_DIR}" "$<CONFIG>" "${fastdb_package_dir}"
        "${PROJECT_SOURCE_DIR}/examples/c" "${CMAKE_C_COMPILER}" "${CMAKE_INSTALL_BINDIR}")
    set_tests_properties(fastdb_installed_package PROPERTIES TIMEOUT 60 LABELS integration)
endif()
