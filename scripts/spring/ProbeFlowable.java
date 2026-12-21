import java.nio.file.*;
import org.flowable.engine.ProcessEngineConfiguration;

class ProbeFlowable {
  public static void main(String[] args) throws Exception {
    var engine =
        ProcessEngineConfiguration.createStandaloneInMemProcessEngineConfiguration()
            .setJdbcUrl("jdbc:h2:mem:probe;DB_CLOSE_DELAY=-1")
            .setAsyncExecutorActivate(false)
            .setHistoryLevel(org.flowable.common.engine.impl.history.HistoryLevel.FULL)
            .setDatabaseSchemaUpdate("true")
            .buildProcessEngine();
    try {
      engine
          .getRepositoryService()
          .createDeployment()
          .addString("instant.bpmn", Files.readString(Path.of("instant.bpmn")))
          .deploy();
      var bean =
          (com.sun.management.OperatingSystemMXBean)
              java.lang.management.ManagementFactory.getOperatingSystemMXBean();
      long cpu = 0;
      for (int i = 0; i < Integer.parseInt(args[0]); i++) {
        if (i == 5) cpu = bean.getProcessCpuTime();
        long start = System.nanoTime();
        var instance = engine.getRuntimeService().startProcessInstanceByKey("Instant");
        if (!instance.isEnded()) throw new IllegalStateException();
        System.out.println("SAMPLE " + (System.nanoTime() - start));
      }
      System.out.println("CPU " + (bean.getProcessCpuTime() - cpu));
      for (String line :
          java.nio.file.Files.readAllLines(java.nio.file.Path.of("/proc/self/status")))
        if (line.startsWith("VmHWM:"))
          System.out.println("RSS " + line.substring(6).trim().split(" ")[0]);
    } finally {
      engine.close();
    }
  }
}
